package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nya-owo/cloudy/internal/music"
)

// Progressive playlist loading: sources implementing music.PlaylistHead answer
// playlist metadata, full TrackIDs and the first screen of tracks in one round
// trip; the remaining tracks hydrate concurrently in the background and append
// to both the visible list and any active playback queue started from it.

const (
	playlistHeadLimit     = 100
	playlistDetailChunk   = 400
	playlistDetailWorkers = 4
)

var (
	fetchPlaylistHead    = sourcePlaylistHead
	fetchPlaylistDetails = sourceDetailsContext
)

// sourcePlaylistHead asks ref's source for playlist metadata, TrackIDs and the
// first limit tracks. Sources without music.PlaylistHead return ErrUnsupported.
func sourcePlaylistHead(ctx context.Context, ref music.Ref, limit int) (*music.Playlist, error) {
	if ref.IsZero() {
		return nil, music.ErrUnavailable
	}
	ext := sourceExtensions(ref)
	head, ok := ext.Library.(music.PlaylistHead)
	if !ok {
		return nil, music.ErrUnsupported
	}
	pl, err := head.PlaylistHead(ctx, ref.ID, limit)
	if err != nil {
		return nil, err
	}
	if pl == nil || pl.ID != ref.ID {
		return nil, music.ErrUnavailable
	}
	music.FromSource(ref.Source, pl.Tracks)
	return pl, nil
}

// sourceDetailsContext asks one source's library for the tracks of ids under ctx.
func sourceDetailsContext(ctx context.Context, source string, ids []string) ([]music.Track, error) {
	lib := sourceExtensions(music.Ref{Source: source}).Library
	if lib == nil {
		return nil, music.ErrUnsupported
	}
	tracks, err := lib.Details(ctx, ids)
	if err == nil {
		music.FromSource(source, tracks)
	}
	return tracks, err
}

// playlistRequest groups the identity and edit-guard generations of one load.
type playlistRequest struct {
	ref      music.Ref
	gen      int
	revision int
	order    int
}

// playlistLoad tracks an in-flight background hydration of a playlist after
// its initial head has rendered.
type playlistLoad struct {
	playlistRequest
	total      int
	hadLiked   bool
	likedStale bool
	cancel     context.CancelFunc
}

// playlistQueue links the player's current queue to a hydrating playlist so
// arriving chunks join the queue seamlessly.
type playlistQueue struct {
	ref      music.Ref
	choice   int
	queueGen int
	gen      int
	account  int
}

// playlistHydrating reports whether ref is still loading tracks or stopped
// with only a partial track list.
func (a *app) playlistHydrating(ref music.Ref) bool {
	return a.plLoads[ref] != nil || a.plIncomplete[ref]
}

// playlistSongsInAll reports the full track count while the open playlist is
// still hydrating, matching the artist page's progressive counter.
func (a *app) playlistSongsInAll(tracks []music.Track) (int, bool) {
	if a.route.page != pagePlaylist {
		return 0, false
	}
	load := a.plLoads[a.route.ref]
	pl := a.playlists[a.route.ref]
	if load == nil || pl == nil || len(tracks) != len(pl.Tracks) || load.total <= len(pl.Tracks) {
		return 0, false
	}
	return load.total, true
}

// listSongsInAll reports the total song count when the current page's song
// list is still progressively loading.
func (a *app) listSongsInAll(tracks []music.Track) (int, bool) {
	if all, ok := a.playlistSongsInAll(tracks); ok {
		return all, true
	}
	return a.artistSongsInAll(tracks)
}

// attachPlaylistQueue remembers that the player's current queue started from a
// hydrating playlist so later chunks append into it.
func (a *app) attachPlaylistQueue(ref music.Ref) {
	if a.plLoads[ref] == nil || a.pl.Radio() != "" || a.inTogether() {
		return
	}
	a.plQueue = &playlistQueue{
		ref:      ref,
		choice:   a.pl.Choice(),
		queueGen: a.pl.QueueGeneration(),
		gen:      a.pl.RadioGeneration(),
		account:  a.accountGen,
	}
}

// maybeAttachPlaylistQueue attaches the active player queue when tracks is the
// unfiltered, unsorted track list of an open hydrating playlist (including a
// full unsorted clone returned by queueShown after an in-list search).
func (a *app) maybeAttachPlaylistQueue(tracks []music.Track) {
	if a.route.page != pagePlaylist || len(tracks) == 0 {
		return
	}
	ref := a.route.ref
	pl := a.playlists[ref]
	if pl == nil || a.plLoads[ref] == nil || len(pl.Tracks) != len(tracks) {
		return
	}
	if &pl.Tracks[0] == &tracks[0] {
		a.attachPlaylistQueue(ref)
		return
	}
	v := &a.plView
	if v.route == a.route && v.sort == 0 && v.album == "" &&
		len(v.whole) == len(pl.Tracks) && len(v.whole) > 0 && &v.whole[0] == &pl.Tracks[0] {
		a.attachPlaylistQueue(ref)
	}
}

func (a *app) playlistQueueActive(ref music.Ref) bool {
	q := a.plQueue
	return q != nil &&
		q.ref == ref &&
		q.choice == a.pl.Choice() &&
		q.queueGen == a.pl.QueueGeneration() &&
		q.gen == a.pl.RadioGeneration() &&
		q.account == a.accountGen &&
		!a.inTogether()
}

// cancelPlaylistLoad stops an active background hydration for ref.
func (a *app) cancelPlaylistLoad(ref music.Ref, markIncomplete bool) {
	if load := a.plLoads[ref]; load != nil {
		load.cancel()
		delete(a.plLoads, ref)
		if markIncomplete && a.playlists[ref] != nil {
			if a.plIncomplete == nil {
				a.plIncomplete = map[music.Ref]bool{}
			}
			a.plIncomplete[ref] = true
			delete(a.playlistAt, ref)
		}
		if len(a.plLoads) == 0 && len(a.loadingPl) == 0 {
			a.flushDeferredLibrarySync()
		}
	}
}

// cancelIdlePlaylistLoads cancels background hydrations for playlists the user
// is neither viewing nor playing, so a newly opened playlist gets full slots.
func (a *app) cancelIdlePlaylistLoads(keep music.Ref) {
	for ref := range a.plLoads {
		if ref == keep || (a.route.page == pagePlaylist && a.route.ref == ref) || a.wantsPlaylist(ref) || a.playlistQueueActive(ref) {
			continue
		}
		a.cancelPlaylistLoad(ref, true)
	}
}

// cancelAllPlaylistLoads stops every active background playlist hydration, e.g.
// when switching accounts.
func (a *app) cancelAllPlaylistLoads(match func(music.Ref) bool) {
	for ref, load := range a.plLoads {
		if match != nil && !match(ref) {
			continue
		}
		load.cancel()
		delete(a.plLoads, ref)
	}
	if match == nil {
		a.plIncomplete = nil
		a.plQueue = nil
		return
	}
	for ref := range a.plIncomplete {
		if match(ref) {
			delete(a.plIncomplete, ref)
		}
	}
	if a.plQueue != nil && match(a.plQueue.ref) {
		a.plQueue = nil
	}
}

// askPlaylistProgressive runs Phase 1 (head) and Phase 2 (background detail
// hydration), falling back to fetchPlaylist when the source lacks PlaylistHead.
func (a *app) askPlaylistProgressive(ref music.Ref, gen, revision, order int) {
	req := playlistRequest{ref: ref, gen: gen, revision: revision, order: order}
	a.cancelIdlePlaylistLoads(ref)
	ends := a.loginEnds()
	existing := a.playlists[ref]
	var reuse map[string]music.Track
	if existing != nil && len(existing.Tracks) > 0 {
		reuse = make(map[string]music.Track, len(existing.Tracks))
		for i := range existing.Tracks {
			tr := existing.Tracks[i]
			if _, ok := reuse[tr.ID]; !ok {
				reuse[tr.ID] = tr
			}
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		stop := cancelOnDone(ends, cancel)
		head, err := fetchPlaylistHead(ctx, ref, playlistHeadLimit)
		stop()
		cancel()
		if errors.Is(err, music.ErrUnsupported) || errors.Is(err, music.ErrNoSource) {
			// Source does not support progressive head loading: use the monolithic path.
			pl, fullErr := fetchPlaylist(ref)
			a.post(func() { a.finishMonolithicPlaylist(req, pl, fullErr) })
			return
		}
		if err != nil {
			a.post(func() { a.finishMonolithicPlaylist(req, nil, err) })
			return
		}
		// If the source returned TrackIDs but no initial tracks at all, fetch
		// the first page before leaving the skeleton so the page never flashes empty.
		var preFetched map[string]music.Track
		initialConsumed := len(head.Tracks)
		if len(head.Tracks) == 0 && len(head.TrackIDs) > 0 && len(reuse) == 0 {
			firstCount := min(len(head.TrackIDs), playlistHeadLimit)
			firstIDs := dedupeIDs(head.TrackIDs[:firstCount])
			pctx, pcancel := context.WithTimeout(context.Background(), 30*time.Second)
			pstop := cancelOnDone(ends, pcancel)
			firstTracks, derr := fetchPlaylistDetails(pctx, ref.Source, firstIDs)
			pstop()
			pcancel()
			if derr == nil {
				preFetched = make(map[string]music.Track, len(firstTracks))
				for i := range firstTracks {
					preFetched[firstTracks[i].ID] = firstTracks[i]
				}
				for _, id := range head.TrackIDs[:firstCount] {
					if tr, ok := preFetched[id]; ok {
						head.Tracks = append(head.Tracks, tr)
					}
				}
				initialConsumed = firstCount
			}
		}
		a.post(func() {
			a.playlistHeadAnswered(req, head, reuse, preFetched, initialConsumed)
		})
	}()
}

// playlistEditStale drops a reply overtaken by a local reorder or heart edit,
// returning true when the caller should stop processing it.
func (a *app) playlistEditStale(req playlistRequest) bool {
	if a.playlists[req.ref] != nil && (req.order != a.orderRevision || a.orderEdits[req.ref] != nil) {
		delete(a.loadingPl, req.ref)
		a.playWanted(req.ref)
		a.flushDeferredLibrarySync()
		return true
	}
	if req.revision != a.likeRevision && a.isLikedPlaylist(req.ref) {
		delete(a.loadingPl, req.ref)
		if a.playlists[req.ref] == nil {
			a.askPlaylist(req.ref)
		} else {
			a.playWanted(req.ref)
			a.flushDeferredLibrarySync()
		}
		return true
	}
	return false
}

func (a *app) finishMonolithicPlaylist(req playlistRequest, pl *music.Playlist, err error) {
	if req.gen != a.accountGen {
		return
	}
	if a.playlistEditStale(req) {
		return
	}
	a.playlistAnswered(req.gen, req.ref, pl, err)
	a.flushDeferredLibrarySync()
}

func (a *app) playlistHeadAnswered(req playlistRequest, head *music.Playlist, reuse, preFetched map[string]music.Track, initialConsumed int) {
	if req.gen != a.accountGen {
		return
	}
	if a.playlistEditStale(req) {
		return
	}

	ref := req.ref
	delete(a.loadingPl, ref)
	wasIncomplete := a.plIncomplete[ref]
	a.cancelPlaylistLoad(ref, false)
	delete(a.plIncomplete, ref)

	allIDs := head.TrackIDs
	head.Tracks = withPrivileges(head.Tracks, a.privKnown)

	var cached map[string]music.Track
	headHydrated := len(head.Tracks) == 0 || preFetched != nil
	if preFetched != nil {
		cached = preFetched
	}

	// In-memory refresh fast path: if we already have all tracks in memory,
	// rebuild immediately; for complete cached playlists, fetch only missing
	// IDs without shrinking the UI. Incomplete playlists stay on the streaming
	// hydration path so progress updates and AppendQueue keep working.
	if len(reuse) > 0 && len(allIDs) > 0 {
		headByID := make(map[string]music.Track, len(head.Tracks))
		for i := range head.Tracks {
			headByID[head.Tracks[i].ID] = head.Tracks[i]
		}
		rebuilt := make([]music.Track, 0, len(allIDs))
		var missing []string
		seenMissing := map[string]bool{}
		for _, id := range allIDs {
			if tr, ok := reuse[id]; ok {
				rebuilt = append(rebuilt, tr)
			} else if tr, ok := headByID[id]; ok {
				rebuilt = append(rebuilt, tr)
				if !seenMissing[id] {
					seenMissing[id] = true
					missing = append(missing, id)
				}
			} else if !seenMissing[id] {
				seenMissing[id] = true
				missing = append(missing, id)
			}
		}
		if len(missing) == 0 {
			head.Tracks = withPrivileges(rebuilt, a.privKnown)
			a.playlists[ref] = head
			if a.playlistAt == nil {
				a.playlistAt = map[music.Ref]time.Time{}
			}
			a.playlistAt[ref] = time.Now()
			a.playWanted(ref)
			a.flushDeferredLibrarySync()
			return
		}
		if !wasIncomplete && len(rebuilt) >= len(head.Tracks) {
			a.hydrateRefreshDiff(req, head, reuse, headByID, missing)
			return
		}
		// Resume an incomplete playlist progressively while reusing tracks
		// already hydrated in memory.
		prefix := make([]music.Track, 0, len(reuse))
		for _, id := range allIDs {
			tr, ok := reuse[id]
			if !ok {
				break
			}
			prefix = append(prefix, tr)
		}
		if len(prefix) >= len(head.Tracks) {
			head.Tracks = withPrivileges(prefix, a.privKnown)
			initialConsumed = len(prefix)
			cached = reuse
			headHydrated = len(prefix) > playlistHeadLimit
		} else {
			cached = reuse
		}
	}

	// Phase 1: publish the initial head tracks immediately so the first screen
	// exits the skeleton after one round trip.
	a.playlists[ref] = head
	if a.playlistAt == nil {
		a.playlistAt = map[music.Ref]time.Time{}
	}

	if len(allIDs) == 0 {
		a.playlistAt[ref] = time.Now()
		a.playWanted(ref)
		a.flushDeferredLibrarySync()
		return
	}

	// Start Phase 2 background hydration for remaining tracks and accurate
	// account-aware privileges on the initial head tracks.
	ctx, cancel := context.WithCancel(context.Background())
	load := &playlistLoad{
		playlistRequest: req,
		total:           len(allIDs),
		hadLiked:        a.liked != nil,
		cancel:          cancel,
	}
	if a.plLoads == nil {
		a.plLoads = map[music.Ref]*playlistLoad{}
	}
	a.plLoads[ref] = load

	// If playback was requested (e.g. card play button), start immediately from
	// the first screen's tracks and let Phase 2 append the rest into the queue.
	a.playWanted(ref)

	headCount := len(head.Tracks)
	headByID := make(map[string]music.Track, headCount)
	for i := range head.Tracks {
		if _, ok := headByID[head.Tracks[i].ID]; !ok {
			headByID[head.Tracks[i].ID] = head.Tracks[i]
		}
	}
	idsCopy := slices.Clone(allIDs)
	ends := a.loginEnds()
	go a.runPlaylistHydration(ctx, ends, load, head, idsCopy, initialConsumed, headCount, headHydrated, headByID, cached)
}

// hydrateRefreshDiff fetches only IDs missing from an already-loaded in-memory
// playlist and swaps the refreshed track list in once they arrive.
func (a *app) hydrateRefreshDiff(req playlistRequest, head *music.Playlist, reuse, headByID map[string]music.Track, missing []string) {
	ref := req.ref
	ctx, cancel := context.WithCancel(context.Background())
	load := &playlistLoad{
		playlistRequest: req,
		total:           len(head.TrackIDs),
		hadLiked:        a.liked != nil,
		cancel:          cancel,
	}
	if a.plLoads == nil {
		a.plLoads = map[music.Ref]*playlistLoad{}
	}
	a.plLoads[ref] = load
	ends := a.loginEnds()
	allIDs := slices.Clone(head.TrackIDs)
	go func() {
		defer cancel()
		stop := cancelOnDone(ends, cancel)
		defer stop()
		fetched, anyFailed := fetchDetailsParallel(ctx, ref.Source, missing)
		if ctx.Err() != nil {
			return
		}
		tracks := make([]music.Track, 0, len(allIDs))
		for _, id := range allIDs {
			if tr, ok := reuse[id]; ok {
				tracks = append(tracks, tr)
			} else if d, ok := fetched[id]; ok {
				if orig, had := headByID[id]; had {
					tracks = append(tracks, mergeTrackPrivilege(orig, d))
				} else {
					tracks = append(tracks, d)
				}
			} else if orig, had := headByID[id]; had {
				tracks = append(tracks, orig)
			}
		}
		a.post(func() {
			if a.accountGen != req.gen || a.plLoads[ref] != load {
				return
			}
			delete(a.plLoads, ref)
			if req.order != a.orderRevision || a.orderEdits[ref] != nil {
				a.flushDeferredLibrarySync()
				return
			}
			if req.revision != a.likeRevision && a.isLikedPlaylist(ref) {
				a.flushDeferredLibrarySync()
				return
			}
			head.Tracks = withPrivileges(tracks, a.privKnown)
			a.playlists[ref] = head
			if anyFailed {
				if a.plIncomplete == nil {
					a.plIncomplete = map[music.Ref]bool{}
				}
				a.plIncomplete[ref] = true
				delete(a.playlistAt, ref)
			} else {
				delete(a.plIncomplete, ref)
				if a.playlistAt == nil {
					a.playlistAt = map[music.Ref]time.Time{}
				}
				a.playlistAt[ref] = time.Now()
			}
			a.playWanted(ref)
			a.flushDeferredLibrarySync()
		})
	}()
}

// runPlaylistHydration fetches all remaining track details in bounded parallel
// batches and delivers contiguous ordered chunks to the main thread.
func (a *app) runPlaylistHydration(
	ctx context.Context,
	ends <-chan struct{},
	load *playlistLoad,
	pl *music.Playlist,
	allIDs []string,
	initialConsumed int,
	headCount int,
	headHydrated bool,
	headByID map[string]music.Track,
	cached map[string]music.Track,
) {
	defer load.cancel()
	stop := cancelOnDone(ends, load.cancel)
	defer stop()

	// Build unique IDs in first-appearance order, skipping IDs already fetched
	// with full privileges unless we still need privilege refresh for the head.
	headNeedPriv := map[string]bool{}
	if !headHydrated {
		for i := range min(initialConsumed, len(allIDs)) {
			if id := allIDs[i]; id != "" {
				headNeedPriv[id] = true
			}
		}
	}
	unique := make([]string, 0, len(allIDs))
	for _, id := range dedupeIDs(allIDs) {
		if _, ok := cached[id]; ok && !headNeedPriv[id] {
			continue
		}
		unique = append(unique, id)
	}

	if len(unique) == 0 {
		var trailing []music.Track
		if initialConsumed < len(allIDs) {
			trailing = make([]music.Track, 0, len(allIDs)-initialConsumed)
			for i := initialConsumed; i < len(allIDs); i++ {
				id := allIDs[i]
				if d, ok := cached[id]; ok {
					if orig, had := headByID[id]; had {
						trailing = append(trailing, mergeTrackPrivilege(orig, d))
					} else {
						trailing = append(trailing, d)
					}
				} else if orig, had := headByID[id]; had {
					trailing = append(trailing, orig)
				}
			}
		}
		a.post(func() {
			if len(trailing) > 0 {
				a.applyPlaylistChunk(load, pl, nil, trailing)
			}
			a.finishPlaylistLoad(load, pl, false)
		})
		return
	}

	// Partition unique IDs into batches of playlistDetailChunk, tracking the
	// contiguous prefix of allIDs whose unique IDs are all assigned to batches <= b.
	batches := chunkIDs(unique, playlistDetailChunk)
	batchOf := make(map[string]int, len(unique))
	for b, chunk := range batches {
		for _, id := range chunk {
			batchOf[id] = b
		}
	}
	// prefixEnd[b] is the largest index k in allIDs such that every ID in
	// allIDs[:k] belongs to batches <= b (or cached).
	prefixEnd := make([]int, len(batches))
	maxBatch := 0
	for i, id := range allIDs {
		if b, ok := batchOf[id]; ok && b > maxBatch {
			maxBatch = b
		}
		prefixEnd[maxBatch] = i + 1
	}
	for b := 1; b < len(batches); b++ {
		if prefixEnd[b] < prefixEnd[b-1] {
			prefixEnd[b] = prefixEnd[b-1]
		}
	}

	var mu sync.Mutex
	fetched := make(map[string]music.Track, len(unique)+len(cached))
	for k, v := range cached {
		fetched[k] = v
	}
	done := make([]bool, len(batches))
	readyBatch := -1
	emitted := initialConsumed
	anyFailed := false

	// headBatch is the highest batch index needed to refresh privileges of head.
	headBatch := 0
	for i := range min(initialConsumed, len(allIDs)) {
		if b, ok := batchOf[allIDs[i]]; ok && b > headBatch {
			headBatch = b
		}
	}

	runDetailBatches(ctx, load.ref.Source, batches, func(b int, tracks []music.Track, err error) {
		mu.Lock()
		if err != nil {
			anyFailed = true
		} else {
			for i := range tracks {
				fetched[tracks[i].ID] = tracks[i]
			}
		}
		done[b] = true

		// Advance contiguous ready batches.
		for readyBatch+1 < len(batches) && done[readyBatch+1] {
			readyBatch++
		}

		var privUpdates map[string]music.Track
		if !headHydrated && readyBatch >= headBatch {
			headHydrated = true
			privUpdates = make(map[string]music.Track, headCount)
			for i := range min(initialConsumed, len(allIDs)) {
				id := allIDs[i]
				if d, ok := fetched[id]; ok {
					privUpdates[id] = d
				}
			}
		}

		var appendTracks []music.Track
		if readyBatch >= 0 {
			target := prefixEnd[readyBatch]
			if target > emitted {
				appendTracks = make([]music.Track, 0, target-emitted)
				for i := emitted; i < target; i++ {
					id := allIDs[i]
					if d, ok := fetched[id]; ok {
						if orig, had := headByID[id]; had {
							appendTracks = append(appendTracks, mergeTrackPrivilege(orig, d))
						} else {
							appendTracks = append(appendTracks, d)
						}
					} else if orig, had := headByID[id]; had {
						appendTracks = append(appendTracks, orig)
					}
				}
				emitted = target
			}
		}
		mu.Unlock()

		if len(privUpdates) > 0 || len(appendTracks) > 0 {
			a.post(func() {
				a.applyPlaylistChunk(load, pl, privUpdates, appendTracks)
			})
		}
	})
	if ctx.Err() != nil {
		return
	}
	a.post(func() {
		a.finishPlaylistLoad(load, pl, anyFailed)
	})
}

func (a *app) applyPlaylistChunk(load *playlistLoad, pl *music.Playlist, privUpdates map[string]music.Track, more []music.Track) {
	if a.accountGen != load.gen || a.plLoads[load.ref] != load || a.playlists[load.ref] != pl {
		return
	}
	if load.order != a.orderRevision || a.orderEdits[load.ref] != nil {
		a.cancelPlaylistLoad(load.ref, false)
		return
	}
	changed := false
	tracks := pl.Tracks
	if len(privUpdates) > 0 && len(tracks) > 0 {
		updated := slices.Clone(tracks)
		for i := range updated {
			if d, ok := privUpdates[updated[i].ID]; ok {
				updated[i] = mergeTrackPrivilege(updated[i], d)
				changed = true
			}
		}
		if changed {
			tracks = updated
			a.pl.Retrack(func(t *music.Track) {
				if t.IsEpisode() || t.LocalPath != "" || t.Source != load.ref.Source {
					return
				}
				if d, ok := privUpdates[t.ID]; ok {
					*t = mergeTrackPrivilege(*t, d)
				}
			})
		}
	}
	if len(more) > 0 {
		more = withPrivileges(more, a.privKnown)
		if a.isLikedPlaylist(load.ref) && a.likeRevision != load.revision {
			have := make(map[music.Ref]bool, len(tracks))
			for i := range tracks {
				have[tracks[i].Ref()] = true
			}
			filtered := make([]music.Track, 0, len(more))
			for i := range more {
				r := more[i].Ref()
				if have[r] {
					continue
				}
				if load.hadLiked {
					if !a.liked[r] {
						continue
					}
				} else {
					load.likedStale = true
					if e := a.likeEdits[r]; e != nil && !e.desired {
						continue
					}
				}
				have[r] = true
				filtered = append(filtered, more[i])
			}
			more = filtered
		}
		if len(more) > 0 {
			next := make([]music.Track, len(tracks)+len(more))
			copy(next, tracks)
			copy(next[len(tracks):], more)
			tracks = next
			changed = true
			if a.playlistQueueActive(load.ref) {
				a.pl.AppendQueue(more)
				if a.resume.from == load.ref && a.resume.gen == a.pl.RadioGeneration() && a.resume.songs != nil {
					for i := range more {
						if more[i].ID != "" {
							a.resume.songs[more[i].Ref()] = true
						}
					}
				}
			}
		}
	}
	if changed {
		pl.Tracks = tracks
	}
}

func (a *app) finishPlaylistLoad(load *playlistLoad, pl *music.Playlist, incomplete bool) {
	if a.accountGen != load.gen || a.plLoads[load.ref] != load {
		return
	}
	delete(a.plLoads, load.ref)
	if a.playlists[load.ref] == pl {
		if incomplete {
			if a.plIncomplete == nil {
				a.plIncomplete = map[music.Ref]bool{}
			}
			a.plIncomplete[load.ref] = true
			delete(a.playlistAt, load.ref)
		} else {
			delete(a.plIncomplete, load.ref)
			if load.likedStale {
				delete(a.playlistAt, load.ref)
			} else {
				if a.playlistAt == nil {
					a.playlistAt = map[music.Ref]time.Time{}
				}
				a.playlistAt[load.ref] = time.Now()
			}
		}
	}
	a.flushDeferredLibrarySync()
}

func (a *app) flushDeferredLibrarySync() {
	if !a.deferredLibrarySync {
		return
	}
	a.deferredLibrarySync = false
	a.refreshLibrary(time.Now())
}

// mergeTrackPrivilege keeps orig's catalog metadata while applying detail's
// account-aware playback hints when available.
func mergeTrackPrivilege(orig, detail music.Track) music.Track {
	if detail.AvailabilityUnknown {
		return orig
	}
	orig.Unavailable = detail.Unavailable
	orig.TakenDown = detail.TakenDown
	orig.AvailabilityUnknown = false
	orig.Badges = detail.Badges
	orig.Downloadable = detail.Downloadable
	if len(detail.Extra) > 0 {
		orig.Extra = detail.Extra
	}
	return orig
}

// chunkIDs slices ids into fixed-size batches.
func chunkIDs(ids []string, size int) [][]string {
	if len(ids) == 0 {
		return nil
	}
	batches := make([][]string, 0, (len(ids)+size-1)/size)
	for i := 0; i < len(ids); i += size {
		batches = append(batches, ids[i:min(i+size, len(ids))])
	}
	return batches
}

// runDetailBatches runs fetchPlaylistDetails across bounded concurrent workers.
func runDetailBatches(
	ctx context.Context,
	source string,
	batches [][]string,
	onBatch func(index int, tracks []music.Track, err error),
) {
	if len(batches) == 0 {
		return
	}
	var mu sync.Mutex
	next := 0
	var wg sync.WaitGroup
	for range min(playlistDetailWorkers, len(batches)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				if ctx.Err() != nil || next >= len(batches) {
					mu.Unlock()
					return
				}
				b := next
				next++
				mu.Unlock()

				bctx, bcancel := context.WithTimeout(ctx, 30*time.Second)
				tracks, err := fetchPlaylistDetails(bctx, source, batches[b])
				bcancel()
				if ctx.Err() != nil {
					return
				}
				onBatch(b, tracks, err)
			}
		}()
	}
	wg.Wait()
}

// fetchDetailsParallel fetches details for ids in bounded concurrent batches,
// reporting whether any batch failed.
func fetchDetailsParallel(ctx context.Context, source string, ids []string) (map[string]music.Track, bool) {
	out := make(map[string]music.Track, len(ids))
	if len(ids) == 0 {
		return out, false
	}
	batches := chunkIDs(ids, playlistDetailChunk)
	var mu sync.Mutex
	anyFailed := false
	runDetailBatches(ctx, source, batches, func(_ int, tracks []music.Track, err error) {
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			anyFailed = true
			return
		}
		for i := range tracks {
			out[tracks[i].ID] = tracks[i]
		}
	})
	return out, anyFailed
}

func dedupeIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// cancelOnDone cancels cancel if done closes before the returned stop is called.
func cancelOnDone(done <-chan struct{}, cancel context.CancelFunc) func() {
	if done == nil {
		return func() {}
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-done:
			cancel()
		case <-finished:
		}
	}()
	return func() { close(finished) }
}
