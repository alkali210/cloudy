package player

import (
	"math/rand/v2"
	"slices"
	"time"

	"github.com/nya-owo/cloudy/internal/music"
)

// The queue as the listener edits it: in play order, as Now Playing lists
// it. Positions are of the play order, not of the queue as it was given.

// PlayNext puts tracks right after the one playing, in their order: those
// already queued move there, the others join the queue. With nothing
// playing, the first of them starts. It returns how many it placed.
func (p *Player) PlayNext(tracks []music.Track) int {
	wasEmpty := len(p.queue) == 0
	hadTrack := p.track != nil
	placed := p.placeNext(tracks)
	if placed > 0 {
		if wasEmpty {
			p.queueGen++
		}
		if !hadTrack {
			p.load(max(p.at, 0))
			p.pinnedNext = max(placed-1, 0)
		} else {
			p.pinnedNext += placed
			p.sync()
		}
	}
	return placed
}

// placeNext puts tracks in the queue without starting playback.
func (p *Player) placeNext(tracks []music.Track) int {
	if len(tracks) == 0 {
		return 0
	}
	var cur music.Ref
	if p.track != nil {
		cur = p.track.Ref()
	}
	placed := 0
	var picked []int // queue indices, in the order asked
	seen := map[music.Ref]bool{}
	for _, t := range tracks {
		if t.Ref() == cur || seen[t.Ref()] {
			continue
		}
		seen[t.Ref()] = true
		k := slices.IndexFunc(p.queue, func(q music.Track) bool { return q.Ref() == t.Ref() })
		if k < 0 {
			p.queue = append(p.queue, t)
			k = len(p.queue) - 1
		} else if pos := slices.Index(p.order, k); pos >= 0 {
			p.order = slices.Delete(p.order, pos, pos+1)
			if pos < p.at {
				p.at--
			} else if pos > p.at && pos <= p.at+p.pinnedNext {
				p.pinnedNext--
			}
		}
		picked = append(picked, k)
		placed++
	}
	if placed == 0 {
		return 0
	}
	p.order = slices.Insert(p.order, p.at+1, picked...)
	return placed
}

// PlayNow plays t at once, put right after the track that was playing,
// and leaves what was to come as it was: a song picked from a search is
// heard now without the queue being replaced by the search's results. A
// radio playing ends, as a queue of its own does. t playing already goes
// on, from where it is.
func (p *Player) PlayNow(t music.Track) {
	p.playNow(t, -1)
}

// PlayNowAt plays t from an explicit point, including when it is already current.
func (p *Player) PlayNowAt(t music.Track, from time.Duration) {
	p.playNow(t, max(from, 0))
}

func (p *Player) playNow(t music.Track, from time.Duration) {
	p.choose()
	p.endRadio()
	if len(p.order) == 0 {
		p.playQueue([]music.Track{t}, 0, max(from, 0))
		return
	}
	if p.track != nil && p.track.Ref() == t.Ref() {
		if from >= 0 {
			if !p.playing && !p.loading && p.out == nil {
				p.loadSkipping(p.at, 0, true, from, 1)
				return
			}
			p.Seek(from)
			if !p.playing && p.out != nil {
				p.resume(false)
				return
			}
		}
		if !p.playing {
			p.TogglePlay()
		}
		return
	}
	if p.placeNext([]music.Track{t}) > 0 {
		p.loadSkipping(p.at+1, 0, true, max(from, 0), 1)
	}
}

// RemoveAt takes the track at pos of the play order out of the queue. The
// track playing stays: there is nothing to play in its place.
func (p *Player) RemoveAt(pos int) bool {
	if pos < 0 || pos >= len(p.order) || pos == p.at {
		return false
	}
	k := p.order[pos]
	p.order = slices.Delete(p.order, pos, pos+1)
	p.queue = slices.Delete(p.queue, k, k+1)
	for i, v := range p.order {
		if v > k {
			p.order[i] = v - 1
		}
	}
	if pos < p.at {
		p.at--
	} else if pos > p.at && pos <= p.at+p.pinnedNext {
		p.pinnedNext--
	}
	p.refill()
	p.sync()
	return true
}

// Reorder moves the tracks at rows of the play order, in their order, to
// before the track at to, or to the end for len(order), as a list dragged
// says: the track playing goes on playing where it lands.
func (p *Player) Reorder(rows []int, to int) {
	if len(rows) == 0 {
		return
	}
	moving := map[int]bool{}
	var moved []int
	for _, r := range rows {
		if r >= 0 && r < len(p.order) && !moving[r] {
			moving[r] = true
			moved = append(moved, p.order[r])
		}
	}
	cur := -1
	if p.at >= 0 && p.at < len(p.order) {
		cur = p.order[p.at]
	}
	kept := make([]int, 0, len(p.order))
	at := 0
	for i, v := range p.order {
		if i == to {
			at = len(kept)
		}
		if !moving[i] {
			kept = append(kept, v)
		}
	}
	if to >= len(p.order) {
		at = len(kept)
	}
	p.order = slices.Insert(kept, at, moved...)
	if cur >= 0 {
		p.at = slices.Index(p.order, cur)
	}
	p.pinnedNext = 0
	p.refill()
	p.sync()
}

// ClearUpcoming leaves only the track playing in the queue, and ends a
// radio, which would only fill it again.
func (p *Player) ClearUpcoming() {
	if p.radio != "" || p.feed != nil {
		p.endRadio()
	}
	p.queueGen++
	p.pinnedNext = 0
	if p.track == nil || p.at < 0 || p.at >= len(p.order) {
		p.queue, p.order, p.at = nil, nil, -1
		p.sync()
		return
	}
	p.queue = []music.Track{p.queue[p.order[p.at]]}
	p.order, p.at = []int{0}, 0
	p.sync()
}

// Clear empties the queue, the track playing too: the music stops, and
// nothing is left to play until something is chosen again. A radio ends.
func (p *Player) Clear() {
	if p.Leaving != nil && p.track != nil {
		p.Leaving()
	}
	if p.radio != "" || p.feed != nil {
		p.endRadio()
	}
	p.tellListened(false)
	p.stop()
	p.queueGen++
	p.pinnedNext = 0
	p.queue, p.order, p.at = nil, nil, -1
	p.track, p.playing, p.err, p.awaiting = nil, false, "", false
	p.lyrics, p.lyricsLoaded, p.lyricsFailed = nil, false, false
	p.lyricsWait.abandon()
	p.lyricsWait = nil
	p.cover, p.coverOf = nil, music.Ref{}
	p.sync()
}

// Retrack lets fix bring what is known of the queued tracks up to date:
// what the listener may play changes with their membership, and a queue
// kept from an earlier run says what was so then.
func (p *Player) Retrack(fix func(*music.Track)) {
	for i := range p.queue {
		fix(&p.queue[i])
	}
	if p.track != nil {
		fix(p.track)
	}
}

// FillQueueGaps restores missing entries after a playlist retry, without
// choosing a track or reopening the one playing. The old queue must still
// match the partial list, including any repeated tracks in their original order.
func (p *Player) FillQueueGaps(partial, full []music.Track) bool {
	if len(partial) == 0 || len(full) <= len(partial) || len(partial) != len(p.queue) || p.at < 0 || p.at >= len(p.order) {
		return false
	}
	for i, t := range partial {
		if p.queue[i].Key() != t.Key() || p.queue[i].LocalPath != t.LocalPath {
			return false
		}
	}
	// Match occurrences, not a set of IDs. Don't change anything if the
	// source replaced or reordered the playlist during the retry.
	positions := make([]int, 0, len(partial))
	added := make([]int, 0, len(full)-len(partial))
	for i, t := range full {
		if j := len(positions); j < len(partial) && partial[j].Key() == t.Key() {
			positions = append(positions, i)
		} else {
			added = append(added, i)
		}
	}
	if len(positions) != len(partial) {
		return false
	}
	next := slices.Clone(full)
	for i, k := range positions {
		next[k] = p.queue[i]
	}
	p.queue = next
	if !p.shuffle && p.pinnedNext == 0 && slices.IsSorted(p.order) {
		p.at = positions[p.at]
		p.order = make([]int, len(full))
		for i := range p.order {
			p.order[i] = i
		}
	} else {
		// Leave a shuffled history or an explicitly rearranged play order intact.
		for i, k := range p.order {
			p.order[i] = positions[k]
		}
		p.appendOrder(added)
	}
	p.sync()
	return true
}

// AppendQueue appends newly loaded tracks of an already-playing list to the
// active queue without disturbing the current track or history. In shuffle
// mode, the new tracks are mixed into the upcoming play order.
func (p *Player) AppendQueue(tracks []music.Track) int {
	if len(tracks) == 0 || len(p.queue) == 0 {
		return 0
	}
	start := len(p.queue)
	p.queue = append(p.queue, tracks...)
	added := make([]int, len(tracks))
	for i := range added {
		added[i] = start + i
	}
	p.appendOrder(added)
	p.sync()
	return len(tracks)
}

func (p *Player) appendOrder(added []int) {
	if p.shuffle && p.at >= 0 && p.at < len(p.order) {
		keep := min(max(p.pinnedNext, 0), len(p.order)-p.at-1)
		split := p.at + 1 + keep
		tail := make([]int, 0, len(p.order)-split+len(added))
		tail = append(tail, p.order[split:]...)
		tail = append(tail, added...)
		rand.Shuffle(len(tail), func(i, j int) { tail[i], tail[j] = tail[j], tail[i] })
		p.order = append(p.order[:split], tail...)
	} else {
		p.order = append(p.order, added...)
	}
}
