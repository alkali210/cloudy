package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
)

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
		return out, nil
	}

	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1"}
	a.mine = []music.Playlist{{ID: "42", Name: "长歌单", Mine: true, TrackCount: total}}
	var qMu sync.Mutex
	var q []func()
	a.testMain = func(fn func()) {
		qMu.Lock()
		q = append(q, fn)
		qMu.Unlock()
	}
	drain := func() {
		for {
			qMu.Lock()
			if len(q) == 0 {
				qMu.Unlock()
				return
			}
			fns := q
			q = nil
			qMu.Unlock()
			for _, fn := range fns {
				fn()
			}
		}
	}

	a.open(route{page: pagePlaylist, ref: ref})
	tt := ui.NewTester(a.view, 1200, 800)
	defer tt.Close()

	// Wait for Phase 1 head to land.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		if a.playlists[ref] != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	pl := a.playlists[ref]
	if pl == nil || len(pl.Tracks) != 100 {
		t.Fatalf("after Phase 1: pl=%v len=%d, want 100", pl != nil, len(pl.Tracks))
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

	// Wait until batch 1 finishes before batch 0, confirming out-of-order
	// completion does not emit tracks out of order.
	<-batch0Ready
	<-batch1Done
	time.Sleep(20 * time.Millisecond)
	drain()
	if len(pl.Tracks) != 100 {
		t.Fatalf("batch 1 appended ahead of batch 0: len=%d", len(pl.Tracks))
	}

	// Release batch 0 and wait for complete hydration.
	close(releaseBatch0)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		if !a.playlistHydrating(ref) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if a.playlistHydrating(ref) {
		t.Fatal("hydration did not complete")
	}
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
	var qMu sync.Mutex
	var q []func()
	a.testMain = func(fn func()) {
		qMu.Lock()
		q = append(q, fn)
		qMu.Unlock()
	}

	a.askPlaylist(ref)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		qMu.Lock()
		fns := q
		q = nil
		qMu.Unlock()
		for _, fn := range fns {
			fn()
		}
		if !a.loadingPl[ref] && !a.playlistHydrating(ref) && len(a.playlists[ref].Tracks) == 501 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(a.playlists[ref].Tracks) != 501 || a.playlists[ref].Tracks[500].Name != "New 999" {
		t.Fatalf("refreshed tracks = %d, last = %+v", len(a.playlists[ref].Tracks), a.playlists[ref].Tracks[len(a.playlists[ref].Tracks)-1])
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

	fetchPlaylistHead = func(_ context.Context, _ music.Ref, _ int) (*music.Playlist, error) {
		return &music.Playlist{
			ID:         "88",
			Name:       "歌单",
			TrackCount: 600,
			Tracks:     []music.Track{fixtureTrack(1, music.Track{Name: "One"})},
			TrackIDs: func() []string {
				s := make([]string, 600)
				for i := range s {
					s[i] = fmt.Sprintf("%d", i+1)
				}
				return s
			}(),
		}, nil
	}
	fetchPlaylistDetails = func(ctx context.Context, _ string, _ []string) ([]music.Track, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		canceled.Store(true)
		return nil, ctx.Err()
	}

	a := newTestApp()
	var qMu sync.Mutex
	var q []func()
	a.testMain = func(fn func()) {
		qMu.Lock()
		q = append(q, fn)
		qMu.Unlock()
	}

	a.askPlaylist(ref)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		qMu.Lock()
		fns := q
		q = nil
		qMu.Unlock()
		for _, fn := range fns {
			fn()
		}
		if a.plLoads[ref] != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	<-started
	a.signedIn(nil)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !canceled.Load() {
		time.Sleep(5 * time.Millisecond)
	}
	if !canceled.Load() {
		t.Fatal("Phase 2 detail context was not cancelled on sign out")
	}
	if a.playlists[ref] != nil || a.plLoads[ref] != nil {
		t.Fatal("playlist state was not cleared on sign out")
	}
}
