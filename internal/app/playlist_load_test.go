package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/player"
)

type mainPump struct {
	mu   sync.Mutex
	q    []func()
	wake chan struct{}
}

func newMainPump(a *app) *mainPump {
	p := &mainPump{wake: make(chan struct{}, 64)}
	a.testMain = func(fn func()) {
		p.mu.Lock()
		p.q = append(p.q, fn)
		p.mu.Unlock()
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
	return p
}

func (p *mainPump) drain() int {
	ran := 0
	for {
		p.mu.Lock()
		if len(p.q) == 0 {
			p.mu.Unlock()
			return ran
		}
		fns := p.q
		p.q = nil
		p.mu.Unlock()
		for _, fn := range fns {
			fn()
			ran++
		}
	}
}

func (p *mainPump) waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		p.drain()
		if cond() {
			return
		}
		select {
		case <-p.wake:
		case <-timer.C:
			t.Fatal("timed out waiting for main-thread condition")
		}
	}
}

// Progressive playlist loading shows the first screen from PlaylistHead,
// keeps reordering disabled until hydration finishes, merges out-of-order
// batches in exact playlist order, and refreshes initial track privileges.
func TestProgressivePlaylistLoadsHeadThenHydrates(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	const total = 900
	ref := neteaseRef(42)
	ids := make([]string, total)
	for i := range total {
		ids[i] = fmt.Sprintf("%d", i+1)
	}
	headTracks := make([]music.Track, 100)
	for i := range headTracks {
		headTracks[i] = fixtureTrack(int64(i+1), music.Track{
			Name:        fmt.Sprintf("Original %d", i+1),
			Duration:    200000,
			Unavailable: i == 0, // web privilege marked VIP song #1 unavailable
		})
	}

	releaseBatch0 := make(chan struct{})
	batch1Done := make(chan struct{})
	batch2Done := make(chan struct{})
	var batch0Started sync.Once
	batch0Ready := make(chan struct{})

	fetchPlaylistHead = func(_ context.Context, got music.Ref, limit int) (*music.Playlist, error) {
		if got != ref || limit != playlistHeadLimit {
			return nil, fmt.Errorf("unexpected head call: %v limit=%d", got, limit)
		}
		return &music.Playlist{
			ID:         "42",
			Name:       "长歌单",
			TrackCount: total,
			Tracks:     slices.Clone(headTracks),
			TrackIDs:   slices.Clone(ids),
		}, nil
	}
	fetchPlaylistDetails = func(ctx context.Context, source string, chunk []string) ([]music.Track, error) {
		if chunk[0] == "1" {
			batch0Started.Do(func() { close(batch0Ready) })
			select {
			case <-releaseBatch0:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		out := make([]music.Track, len(chunk))
		for i, id := range chunk {
			out[i] = music.Track{
				ID:          id,
				Source:      source,
				Name:        "Detail " + id,
				Duration:    200000,
				Unavailable: false,
				Extra:       json.RawMessage(`{"privilege":{"pl":320000,"st":0}}`),
			}
		}
		if chunk[0] == "401" {
			close(batch1Done)
		}
		if chunk[0] == "801" {
			close(batch2Done)
		}
		return out, nil
	}

	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1"}
	a.mine = []music.Playlist{{ID: "42", Name: "长歌单", Mine: true, TrackCount: total}}
	pump := newMainPump(a)

	a.open(route{page: pagePlaylist, ref: ref})
	tt := ui.NewTester(a.view, 1200, 800)
	defer tt.Close()

	pump.waitUntil(t, func() bool { return a.playlists[ref] != nil })
	pl := a.playlists[ref]
	if len(pl.Tracks) != 100 {
		t.Fatalf("after Phase 1: len=%d, want 100", len(pl.Tracks))
	}
	if !a.playlistHydrating(ref) {
		t.Fatal("expected playlistHydrating during Phase 2")
	}
	if a.orderable(pl.Tracks) != nil {
		t.Fatal("playlist must not be orderable while hydrating")
	}
	if all, ok := a.listSongsInAll(pl.Tracks); !ok || all != total {
		t.Fatalf("listSongsInAll = (%d, %v), want (%d, true)", all, ok, total)
	}
	a.redraw()
	tt.Frame()
	if _, ok := tt.Find("Original 1"); !ok {
		t.Fatalf("first screen did not render head song: %v", tt.Texts())
	}

	// Start playing during Phase 2; remaining tracks must append to the queue.
	a.playList(pl.Tracks, false)
	if len(a.pl.Queue()) != 100 {
		t.Fatalf("initial queue len = %d, want 100", len(a.pl.Queue()))
	}

	// Wait until later batches finish while batch 0 is still blocked; out-of-order
	// completion must not post or append tracks ahead of batch 0.
	<-batch0Ready
	<-batch1Done
	<-batch2Done
	pump.drain()
	if len(pl.Tracks) != 100 {
		t.Fatalf("later batches appended ahead of batch 0: len=%d", len(pl.Tracks))
	}

	// Release batch 0 and wait for complete hydration.
	close(releaseBatch0)
	pump.waitUntil(t, func() bool { return !a.playlistHydrating(ref) })

	if len(pl.Tracks) != total {
		t.Fatalf("final tracks len = %d, want %d", len(pl.Tracks), total)
	}
	// Original head metadata is kept while VIP privilege is updated.
	if pl.Tracks[0].Name != "Original 1" || pl.Tracks[0].Unavailable {
		t.Fatalf("head track 0 = %+v, want Original 1 playable", pl.Tracks[0])
	}
	if pl.Tracks[899].ID != "900" {
		t.Fatalf("last track ID = %s, want 900", pl.Tracks[899].ID)
	}
	if len(a.pl.Queue()) != total {
		t.Fatalf("player queue len = %d, want %d", len(a.pl.Queue()), total)
	}
	if a.orderable(pl.Tracks) == nil {
		t.Fatal("playlist should be orderable once hydration completes")
	}
}

// Refreshing an already-loaded playlist reuses in-memory tracks and requests
// only newly added track IDs instead of re-fetching the entire list.
func TestProgressivePlaylistRefreshDiffsInMemory(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	ref := neteaseRef(77)
	existing := make([]music.Track, 500)
	allIDs := make([]string, 501)
	for i := range 500 {
		existing[i] = fixtureTrack(int64(i+1), music.Track{Name: fmt.Sprintf("Old %d", i+1), Duration: 180000})
		allIDs[i] = fmt.Sprintf("%d", i+1)
	}
	allIDs[500] = "999"

	var requested []string
	var reqMu sync.Mutex
	fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
		return &music.Playlist{
			ID:         "77",
			Name:       "歌单",
			TrackCount: 501,
			Tracks:     slices.Clone(existing[:100]),
			TrackIDs:   slices.Clone(allIDs),
		}, nil
	}
	fetchPlaylistDetails = func(_ context.Context, source string, chunk []string) ([]music.Track, error) {
		reqMu.Lock()
		requested = append(requested, chunk...)
		reqMu.Unlock()
		out := make([]music.Track, len(chunk))
		for i, id := range chunk {
			out[i] = music.Track{ID: id, Source: source, Name: "New " + id, Duration: 180000}
		}
		return out, nil
	}

	a := newTestApp()
	a.playlists[ref] = &music.Playlist{ID: "77", Name: "歌单", TrackCount: 500, Tracks: existing}
	a.playlistAt = map[music.Ref]time.Time{ref: time.Now().Add(-time.Minute)}
	pump := newMainPump(a)

	a.askPlaylist(ref)
	pump.waitUntil(t, func() bool {
		return !a.loadingPl[ref] && !a.playlistHydrating(ref) && len(a.playlists[ref].Tracks) == 501
	})
	if a.playlists[ref].Tracks[500].Name != "New 999" {
		t.Fatalf("last track = %+v, want New 999", a.playlists[ref].Tracks[500])
	}
	reqMu.Lock()
	defer reqMu.Unlock()
	if !slices.Equal(requested, []string{"999"}) {
		t.Fatalf("requested details = %v, want only [999]", requested)
	}
}

// Switching accounts cancels in-flight progressive playlist hydration.
func TestProgressivePlaylistAccountSwitchCancels(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	ref := neteaseRef(88)
	var canceled atomic.Bool
	started := make(chan struct{}, 4)
	done := make(chan struct{})

	fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
		ids := make([]string, 600)
		for i := range ids {
			ids[i] = fmt.Sprintf("%d", i+1)
		}
		return &music.Playlist{
			ID:         "88",
			Name:       "歌单",
			TrackCount: 600,
			Tracks:     []music.Track{fixtureTrack(1, music.Track{Name: "One"})},
			TrackIDs:   ids,
		}, nil
	}
	var closeOnce sync.Once
	fetchPlaylistDetails = func(ctx context.Context, _ string, _ []string) ([]music.Track, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		canceled.Store(true)
		closeOnce.Do(func() { close(done) })
		return nil, ctx.Err()
	}

	a := newTestApp()
	pump := newMainPump(a)

	a.askPlaylist(ref)
	pump.waitUntil(t, func() bool { return a.plLoads[ref] != nil })
	<-started
	a.signedIn(nil)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Phase 2 detail context was not cancelled on sign out")
	}
	if !canceled.Load() || a.playlists[ref] != nil || a.plLoads[ref] != nil {
		t.Fatal("playlist state was not cleared on sign out")
	}
}

// Clearing upcoming tracks or entering a shared room detaches the active queue
// so later hydration batches never repopulate the cleared or shared queue.
func TestProgressivePlaylistClearUpcomingAndShareDetachQueue(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	for _, action := range []string{"clearUpcoming", "shareKeep"} {
		t.Run(action, func(t *testing.T) {
			ref := neteaseRef(101)
			ids := make([]string, 500)
			for i := range ids {
				ids[i] = fmt.Sprintf("%d", i+1)
			}
			headTracks := make([]music.Track, 100)
			for i := range headTracks {
				headTracks[i] = fixtureTrack(int64(i+1), music.Track{Name: fmt.Sprintf("Song %d", i+1), Duration: 180000})
			}

			release := make(chan struct{})
			fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
				return &music.Playlist{
					ID:         "101",
					Name:       "歌单",
					TrackCount: len(ids),
					Tracks:     slices.Clone(headTracks),
					TrackIDs:   slices.Clone(ids),
				}, nil
			}
			fetchPlaylistDetails = func(ctx context.Context, source string, chunk []string) ([]music.Track, error) {
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				out := make([]music.Track, len(chunk))
				for i, id := range chunk {
					out[i] = music.Track{ID: id, Source: source, Name: "Song " + id, Duration: 180000}
				}
				return out, nil
			}

			a := newTestApp()
			a.route = route{page: pagePlaylist, ref: ref}
			pump := newMainPump(a)
			a.askPlaylist(ref)
			pump.waitUntil(t, func() bool { return a.playlists[ref] != nil && a.plLoads[ref] != nil })

			a.playList(a.playlists[ref].Tracks, false)
			if len(a.pl.Queue()) != 100 {
				t.Fatalf("initial queue len = %d, want 100", len(a.pl.Queue()))
			}

			switch action {
			case "clearUpcoming":
				a.pl.ClearUpcoming()
			case "shareKeep":
				// Share keeping the same current track (ID "1") must still detach.
				a.pl.Share([]music.Track{headTracks[0], fixtureTrack(999, music.Track{Name: "Room"})}, nil, player.ModeLoop, 0, 0, false)
			}
			wantLen := len(a.pl.Queue())

			close(release)
			pump.waitUntil(t, func() bool { return !a.playlistHydrating(ref) })
			if got := len(a.pl.Queue()); got != wantLen {
				t.Fatalf("after %s and hydration, queue len = %d, want %d", action, got, wantLen)
			}
		})
	}
}

// Resuming a hydrating playlist or picking a song from an in-list search attaches
// the player queue so arriving batches append into it.
func TestProgressivePlaylistResumeAndSearchClickAttachQueue(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	for _, mode := range []string{"resume", "searchClick"} {
		t.Run(mode, func(t *testing.T) {
			ref := neteaseRef(102)
			ids := make([]string, 500)
			for i := range ids {
				ids[i] = fmt.Sprintf("%d", i+1)
			}
			headTracks := make([]music.Track, 100)
			for i := range headTracks {
				headTracks[i] = fixtureTrack(int64(i+1), music.Track{Name: fmt.Sprintf("Track %d", i+1), Duration: 180000})
			}

			release := make(chan struct{})
			fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
				return &music.Playlist{
					ID:         "102",
					Name:       "歌单",
					TrackCount: len(ids),
					Tracks:     slices.Clone(headTracks),
					TrackIDs:   slices.Clone(ids),
				}, nil
			}
			fetchPlaylistDetails = func(ctx context.Context, source string, chunk []string) ([]music.Track, error) {
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				out := make([]music.Track, len(chunk))
				for i, id := range chunk {
					out[i] = music.Track{ID: id, Source: source, Name: "Track " + id, Duration: 180000}
				}
				return out, nil
			}

			a := newTestApp()
			a.route = route{page: pagePlaylist, ref: ref}
			pump := newMainPump(a)
			a.askPlaylist(ref)
			pump.waitUntil(t, func() bool { return a.playlists[ref] != nil && a.plLoads[ref] != nil })

			pl := a.playlists[ref]
			if mode == "resume" {
				a.resumeList(pl, 5, 10*time.Second)
			} else {
				// Simulate an active in-list search where queueShown clones plView.whole.
				a.plView = plView{
					route:   a.route,
					asked:   "Track 5",
					matched: true,
					whole:   pl.Tracks,
					tracks:  []music.Track{pl.Tracks[4]},
				}
				q, at := a.queueShown(a.plView.tracks, 0)
				a.playPicked(q, at)
			}
			if len(a.pl.Queue()) != 100 {
				t.Fatalf("initial queue len = %d, want 100", len(a.pl.Queue()))
			}

			close(release)
			pump.waitUntil(t, func() bool { return !a.playlistHydrating(ref) })
			if got := len(a.pl.Queue()); got != len(ids) {
				t.Fatalf("after %s and hydration, queue len = %d, want %d", mode, got, len(ids))
			}
		})
	}
}

// Empty-head fallback skips missing tracks without duplicating existing head
// entries, and still appends duplicate IDs appearing after the initial window.
func TestProgressivePlaylistEmptyHeadPartialDetailsNoDuplicates(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	ref := neteaseRef(103)
	// First 100 IDs have ID "2" missing from details; ID "1" repeats at index 100.
	ids := make([]string, 102)
	for i := range 100 {
		ids[i] = fmt.Sprintf("%d", i+1)
	}
	ids[100] = "1"
	ids[101] = "102"

	fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
		return &music.Playlist{
			ID:         "103",
			Name:       "空首屏",
			TrackCount: len(ids),
			Tracks:     nil,
			TrackIDs:   slices.Clone(ids),
		}, nil
	}
	fetchPlaylistDetails = func(_ context.Context, source string, chunk []string) ([]music.Track, error) {
		out := make([]music.Track, 0, len(chunk))
		for _, id := range chunk {
			if id == "2" {
				continue // missing track
			}
			out = append(out, music.Track{ID: id, Source: source, Name: "Song " + id, Duration: 180000})
		}
		return out, nil
	}

	a := newTestApp()
	pump := newMainPump(a)
	a.askPlaylist(ref)
	pump.waitUntil(t, func() bool { return a.playlists[ref] != nil && !a.playlistHydrating(ref) })

	got := a.playlists[ref].Tracks
	// 99 songs from first 100 (ID 2 missing) + repeated ID 1 + ID 102 = 101.
	if len(got) != 101 {
		t.Fatalf("final len = %d, want 101", len(got))
	}
	if got[0].ID != "1" || got[1].ID != "3" || got[99].ID != "1" || got[100].ID != "102" {
		t.Fatalf("unexpected order: [0]=%s [1]=%s [99]=%s [100]=%s", got[0].ID, got[1].ID, got[99].ID, got[100].ID)
	}
}

// Refresh diff marks the playlist incomplete on batch failure instead of caching
// dropped songs, and reopening an incomplete playlist streams remaining chunks.
func TestProgressivePlaylistIncompleteReopenStreamsAndDiffMarksFailure(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	ref := neteaseRef(104)
	existing := make([]music.Track, 200)
	allIDs := make([]string, 650)
	for i := range allIDs {
		allIDs[i] = fmt.Sprintf("%d", i+1)
		if i < len(existing) {
			existing[i] = fixtureTrack(int64(i+1), music.Track{Name: fmt.Sprintf("Old %d", i+1), Duration: 180000})
		}
	}

	fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
		return &music.Playlist{
			ID:         "104",
			Name:       "歌单",
			TrackCount: len(allIDs),
			Tracks:     slices.Clone(existing[:100]),
			TrackIDs:   slices.Clone(allIDs),
		}, nil
	}

	// Part 1: complete playlist refresh with a failing detail batch must mark
	// plIncomplete and clear playlistAt rather than caching a truncated list.
	fetchPlaylistDetails = func(_ context.Context, _ string, _ []string) ([]music.Track, error) {
		return nil, errors.New("network error")
	}
	a := newTestApp()
	a.playlists[ref] = &music.Playlist{ID: "104", Name: "歌单", TrackCount: 200, Tracks: slices.Clone(existing)}
	a.playlistAt = map[music.Ref]time.Time{ref: time.Now().Add(-time.Minute)}
	pump := newMainPump(a)

	a.askPlaylist(ref)
	pump.waitUntil(t, func() bool { return !a.loadingPl[ref] && a.plLoads[ref] == nil })
	if !a.plIncomplete[ref] || !a.playlistAt[ref].IsZero() {
		t.Fatalf("expected failed diff to set plIncomplete and clear playlistAt: incomplete=%v at=%v", a.plIncomplete[ref], a.playlistAt[ref])
	}

	// Part 2: reopening the now-incomplete playlist streams progressively and
	// appends arriving batches into a queue started before completion.
	release := make(chan struct{})
	fetchPlaylistDetails = func(ctx context.Context, source string, chunk []string) ([]music.Track, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		out := make([]music.Track, len(chunk))
		for i, id := range chunk {
			out[i] = music.Track{ID: id, Source: source, Name: "New " + id, Duration: 180000}
		}
		return out, nil
	}
	a.route = route{page: pagePlaylist, ref: ref}
	a.askPlaylist(ref)
	pump.waitUntil(t, func() bool { return a.plLoads[ref] != nil })
	if len(a.playlists[ref].Tracks) != 200 {
		t.Fatalf("reopened incomplete playlist shrunk to %d, want 200", len(a.playlists[ref].Tracks))
	}
	a.playList(a.playlists[ref].Tracks, false)
	close(release)
	pump.waitUntil(t, func() bool { return !a.playlistHydrating(ref) })
	if len(a.playlists[ref].Tracks) != len(allIDs) || len(a.pl.Queue()) != len(allIDs) {
		t.Fatalf("tracks=%d queue=%d, want %d", len(a.playlists[ref].Tracks), len(a.pl.Queue()), len(allIDs))
	}
}

// Privilege retracking skips local files, and a heart edit before a.liked has
// loaded does not drop the rest of a hydrating Liked Songs playlist.
func TestProgressivePlaylistRetrackKeepsLocalAndLikeEditWithoutLikedMap(t *testing.T) {
	oldHead, oldDetails := fetchPlaylistHead, fetchPlaylistDetails
	t.Cleanup(func() { fetchPlaylistHead, fetchPlaylistDetails = oldHead, oldDetails })

	ref := neteaseRef(105)
	ids := make([]string, 500)
	for i := range ids {
		ids[i] = fmt.Sprintf("%d", i+1)
	}
	headTracks := make([]music.Track, 100)
	for i := range headTracks {
		headTracks[i] = fixtureTrack(int64(i+1), music.Track{Name: fmt.Sprintf("Liked %d", i+1), Duration: 180000})
	}

	release := make(chan struct{})
	fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
		return &music.Playlist{
			ID:         "105",
			Name:       "我喜欢的音乐",
			Fixed:      true,
			TrackCount: len(ids),
			Tracks:     slices.Clone(headTracks),
			TrackIDs:   slices.Clone(ids),
		}, nil
	}
	fetchPlaylistDetails = func(ctx context.Context, source string, chunk []string) ([]music.Track, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		out := make([]music.Track, len(chunk))
		for i, id := range chunk {
			out[i] = music.Track{
				ID:          id,
				Source:      source,
				Name:        "Liked " + id,
				Duration:    180000,
				Unavailable: id == "1", // detail says unavailable, must not overwrite LocalPath track
			}
		}
		return out, nil
	}

	a := newTestApp()
	a.profile = &music.Account{ID: "1"}
	a.mine = []music.Playlist{{ID: "105", Name: "我喜欢的音乐", Fixed: true, Mine: true, TrackCount: len(ids)}}
	a.liked = nil // initial library sync not completed yet
	// Put a local-file copy of track 1 in the player queue.
	localTrack := fixtureTrack(1, music.Track{Name: "Local 1", LocalPath: "C:/music/1.flac", Unavailable: false})
	a.pl.PlayQueue([]music.Track{localTrack}, 0)

	pump := newMainPump(a)
	a.askPlaylist(ref)
	pump.waitUntil(t, func() bool { return a.playlists[ref] != nil && a.plLoads[ref] != nil })

	// Simulate a heart toggle before a.liked was synced from the server.
	a.setLiked(neteaseRef(9999), true)
	a.likeRevision++

	close(release)
	pump.waitUntil(t, func() bool { return !a.playlistHydrating(ref) })

	if got := len(a.playlists[ref].Tracks); got != len(ids) {
		t.Fatalf("liked playlist tracks = %d, want %d (must not drop all songs when a.liked was unset)", got, len(ids))
	}
	if a.pl.Current() == nil || a.pl.Current().Unavailable {
		t.Fatalf("Retrack overwrote local file track availability: %+v", a.pl.Current())
	}
	if !a.playlistAt[ref].IsZero() {
		t.Fatalf("expected likedStale to leave playlistAt zero for next refresh")
	}
}
