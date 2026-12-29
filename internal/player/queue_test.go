package player

import (
	"slices"
	"strconv"
	"testing"

	"github.com/nya-owo/cloudy/internal/music"
)

// queued returns a player with tracks of ids queued, the one at at playing,
// without loading it.
func queued(at int, ids ...int64) *Player {
	p := New(func(func()) {})
	p.Media = testMedia{}
	for i, id := range ids {
		p.queue = append(p.queue, music.Track{Source: "netease", ID: strconv.FormatInt(id, 10)})
		p.order = append(p.order, i)
	}
	p.at = at
	t := p.queue[at]
	p.track = &t
	return p
}

// playOrder is the IDs of the queue in play order.
func playOrder(p *Player) []int64 {
	var out []int64
	for _, k := range p.order {
		out = append(out, num(p.queue[k]))
	}
	return out
}

// Songs asked to play next go right after the one playing, in their order;
// one already queued moves there rather than playing twice.
func TestPlayNext(t *testing.T) {
	p := queued(1, 1, 2, 3, 4)
	n := p.PlayNext([]music.Track{{Source: "netease", ID: "9"}, {Source: "netease", ID: "4"}, {Source: "netease", ID: "2"}})
	if n != 2 {
		t.Errorf("placed %d, want 2: the song playing stays where it is", n)
	}
	if got := playOrder(p); !slices.Equal(got, []int64{1, 2, 9, 4, 3}) {
		t.Errorf("order %v", got)
	}
	if p.queue[p.order[p.at]].ID != "2" {
		t.Errorf("playing %v, want 2", p.queue[p.order[p.at]].ID)
	}
}

// Removing a song keeps the one playing; the song playing cannot go.
func TestRemoveAt(t *testing.T) {
	p := queued(2, 1, 2, 3, 4)
	if p.RemoveAt(2) {
		t.Error("removed the song playing")
	}
	if !p.RemoveAt(0) {
		t.Fatal("did not remove the first")
	}
	if got := playOrder(p); !slices.Equal(got, []int64{2, 3, 4}) {
		t.Errorf("order %v", got)
	}
	if p.queue[p.order[p.at]].ID != "3" {
		t.Errorf("playing %v, want 3", p.queue[p.order[p.at]].ID)
	}
}

// Dragged rows land before the row they are dropped on, and the song
// playing goes on being the one marked.
func TestReorder(t *testing.T) {
	p := queued(1, 1, 2, 3, 4, 5)
	p.Reorder([]int{3, 4}, 1)
	if got := playOrder(p); !slices.Equal(got, []int64{1, 4, 5, 2, 3}) {
		t.Errorf("order %v", got)
	}
	if p.queue[p.order[p.at]].ID != "2" {
		t.Errorf("playing %v, want 2", p.queue[p.order[p.at]].ID)
	}
	p.Reorder([]int{0}, 5)
	if got := playOrder(p); !slices.Equal(got, []int64{4, 5, 2, 3, 1}) {
		t.Errorf("to the end: order %v", got)
	}
}

// Clearing what is to come leaves the song playing alone.
func TestClearUpcoming(t *testing.T) {
	p := queued(2, 1, 2, 3, 4)
	p.ClearUpcoming()
	if got := playOrder(p); !slices.Equal(got, []int64{3}) || p.at != 0 {
		t.Errorf("order %v at %d", got, p.at)
	}
}

func TestClear(t *testing.T) {
	p := queued(2, 1, 2, 3, 4)
	p.track = &p.queue[p.order[p.at]]
	p.Clear()
	if len(p.Queue()) != 0 || p.Current() != nil || p.at != -1 || p.Playing() {
		t.Errorf("left %d songs, current %v, at %d", len(p.Queue()), p.Current(), p.at)
	}
}

// Appending newly loaded playlist tracks keeps the current song and history
// intact in both sequential and shuffle modes.
func TestAppendQueue(t *testing.T) {
	p := queued(1, 1, 2, 3)
	if n := p.AppendQueue([]music.Track{{Source: "netease", ID: "4"}, {Source: "netease", ID: "5"}}); n != 2 {
		t.Fatalf("added %d, want 2", n)
	}
	if got := playOrder(p); !slices.Equal(got, []int64{1, 2, 3, 4, 5}) || p.at != 1 {
		t.Fatalf("sequential order %v at %d", got, p.at)
	}

	ps := queued(1, 1, 2, 3)
	ps.shuffle = true
	before := slices.Clone(playOrder(ps)[:ps.at+1])
	ps.AppendQueue([]music.Track{{Source: "netease", ID: "4"}, {Source: "netease", ID: "5"}, {Source: "netease", ID: "6"}})
	got := playOrder(ps)
	if !slices.Equal(got[:ps.at+1], before) {
		t.Fatalf("shuffle changed played prefix: got %v want prefix %v", got[:ps.at+1], before)
	}
	if len(got) != 6 {
		t.Fatalf("shuffle queue len = %d, want 6", len(got))
	}
}

// Clearing the queue or switching to a shared room advances QueueGeneration so
// background playlist appends detach from the replaced queue.
func TestQueueGenerationAdvancesOnReplaceClearAndShare(t *testing.T) {
	p := queued(0, 1, 2, 3)
	g0 := p.QueueGeneration()
	p.ClearUpcoming()
	g1 := p.QueueGeneration()
	if g1 <= g0 {
		t.Fatalf("ClearUpcoming did not advance QueueGeneration: %d -> %d", g0, g1)
	}
	// Share with keep=true (same current track) must still advance QueueGeneration.
	p.Share([]music.Track{{Source: "netease", ID: "1"}, {Source: "netease", ID: "9"}}, nil, ModeLoop, 0, 0, false)
	g2 := p.QueueGeneration()
	if g2 <= g1 {
		t.Fatalf("Share(keep=true) did not advance QueueGeneration: %d -> %d", g1, g2)
	}
	p.Clear()
	g3 := p.QueueGeneration()
	if g3 <= g2 {
		t.Fatalf("Clear did not advance QueueGeneration: %d -> %d", g2, g3)
	}
}

// Appending tracks in shuffle mode preserves songs explicitly scheduled with
// PlayNext right after the current track while shuffling newly arrived songs
// into the rest of the upcoming order.
func TestAppendQueueShuffleKeepsPinnedPlayNext(t *testing.T) {
	p := queued(0, 1, 2, 3, 4)
	p.shuffle = true
	p.PlayNext([]music.Track{
		{Source: "netease", ID: "90"},
		{Source: "netease", ID: "91"},
	})
	var more []music.Track
	for i := 100; i < 160; i++ {
		more = append(more, music.Track{Source: "netease", ID: strconv.Itoa(i)})
	}
	p.AppendQueue(more)
	got := playOrder(p)
	if len(got) != 66 {
		t.Fatalf("queue len = %d, want 66", len(got))
	}
	if got[p.at+1] != 90 || got[p.at+2] != 91 {
		t.Fatalf("PlayNext tracks were shuffled away: next two = %v, want [90 91]", got[p.at+1:p.at+3])
	}
}
