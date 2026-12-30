package app

import (
	"encoding/base64"
	"errors"
	"net/url"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
)

// parseOrpheusLink decodes PC web base64 JSON payloads, mobile path/query
// schemes, nm/* routes, openurl wrappers, and --webcmd prefixes.
func TestParseOrpheusLink(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	cases := []struct {
		name     string
		raw      string
		wantOK   bool
		wantKind orpheusKind
		wantID   string
		wantCmd  string
		wantQ    string
	}{
		{
			name:     "pc web song play numeric id",
			raw:      "orpheus://" + b64(`{"type":"song","id":186016,"cmd":"play","channel":"webset"}`),
			wantOK:   true,
			wantKind: orpheusSong,
			wantID:   "186016",
			wantCmd:  "play",
		},
		{
			name:     "pc web song download string id trailing slash",
			raw:      "orpheus://" + b64(`{"type":"song","id":"186016","cmd":"download"}`) + "/",
			wantOK:   true,
			wantKind: orpheusSong,
			wantID:   "186016",
			wantCmd:  "download",
		},
		{
			name:     "pc web playlist percent-encoded padding",
			raw:      "orpheus://" + url.PathEscape(b64(`{"type":"playlist","id":3778678,"cmd":"play"}`)),
			wantOK:   true,
			wantKind: orpheusPlaylist,
			wantID:   "3778678",
			wantCmd:  "play",
		},
		{
			name:     "pc web album raw url base64",
			raw:      "orpheus://" + base64.RawURLEncoding.EncodeToString([]byte(`{"type":"album","id":32311,"cmd":"play"}`)),
			wantOK:   true,
			wantKind: orpheusAlbum,
			wantID:   "32311",
			wantCmd:  "play",
		},
		{
			name:     "mobile share song path with query",
			raw:      "orpheus://song/186016?shareExt=%7B%7D",
			wantOK:   true,
			wantKind: orpheusSong,
			wantID:   "186016",
		},
		{
			name:     "mobile share song with isDownload",
			raw:      "orpheus://song/186016?isDownload=true",
			wantOK:   true,
			wantKind: orpheusSong,
			wantID:   "186016",
			wantCmd:  "download",
		},
		{
			name:     "nm artist home query",
			raw:      "orpheus://nm/artist/home?id=6452&type=artist",
			wantOK:   true,
			wantKind: orpheusArtist,
			wantID:   "6452",
		},
		{
			name:     "nm user home query",
			raw:      "orpheus://nm/user/home?id=1",
			wantOK:   true,
			wantKind: orpheusUser,
			wantID:   "1",
		},
		{
			name:     "djradio path",
			raw:      "orpheus://djradio/336355127",
			wantOK:   true,
			wantKind: orpheusPodcast,
			wantID:   "336355127",
		},
		{
			name:     "program path",
			raw:      "orpheus://program/2512345",
			wantOK:   true,
			wantKind: orpheusProgram,
			wantID:   "2512345",
		},
		{
			name:     "openurl wrapping hash web playlist",
			raw:      "orpheus://openurl?url=" + url.QueryEscape("https://music.163.com/#/playlist?id=3778678"),
			wantOK:   true,
			wantKind: orpheusPlaylist,
			wantID:   "3778678",
		},
		{
			name:     "openurl wrapping listen together invite",
			raw:      "orpheus://openurl?url=" + url.QueryEscape("https://st.music.163.com/listen-together/multishare/index.html?roomId=r1&inviterId=2"),
			wantOK:   true,
			wantKind: orpheusTogether,
		},
		{
			name:     "search keyword",
			raw:      "orpheus://search?keyword=" + url.QueryEscape("晴天"),
			wantOK:   true,
			wantKind: orpheusSearch,
			wantQ:    "晴天",
		},
		{
			name:     "webcmd prefix stripped",
			raw:      `--webcmd="orpheus://album/32311"`,
			wantOK:   true,
			wantKind: orpheusAlbum,
			wantID:   "32311",
		},
		{
			name:     "bare scheme activates window",
			raw:      "orpheus://",
			wantOK:   true,
			wantKind: orpheusActivate,
		},
		{
			name:     "internal shell url activates window",
			raw:      "orpheus://orpheus/pub/app.html",
			wantOK:   true,
			wantKind: orpheusActivate,
		},
		{
			name:     "non-numeric id rejected as unsupported",
			raw:      "orpheus://song/not-an-id",
			wantOK:   true,
			wantKind: orpheusUnsupported,
		},
		{
			name:   "non-orpheus ignored",
			raw:    "cloudy://plugin/install?repo=alkali210/cloudy-netease",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseOrpheusLink(tc.raw)
			if ok != tc.wantOK {
				t.Fatalf("parseOrpheusLink(%q) ok=%v, want %v (got=%+v)", tc.raw, ok, tc.wantOK, got)
			}
			if !ok {
				return
			}
			if got.kind != tc.wantKind || got.id != tc.wantID || got.cmd != tc.wantCmd || got.query != tc.wantQ {
				t.Fatalf("parseOrpheusLink(%q) = %+v, want kind=%v id=%q cmd=%q query=%q",
					tc.raw, got, tc.wantKind, tc.wantID, tc.wantCmd, tc.wantQ)
			}
		})
	}
}

// Cold-start orpheus:// links wait until signedIn finishes so startup resets do
// not discard them; song, playlist, artist, user, and podcast targets route cleanly.
func TestOpenOrpheusLinkDispatchAndColdStart(t *testing.T) {
	oldDetails := trackDetails
	t.Cleanup(func() { trackDetails = oldDetails })

	var detailsCalls atomic.Int32
	trackDetails = func(source string, ids []string) ([]music.Track, error) {
		detailsCalls.Add(1)
		out := make([]music.Track, len(ids))
		for i, id := range ids {
			out[i] = music.Track{Source: source, ID: id, Name: "Song " + id, Duration: 180000}
		}
		return out, nil
	}

	a := newTestApp()
	pump := newMainPump(a)

	// Cold start: link arrives before signedIn finishes and must be buffered.
	if !a.openOrpheusLink("orpheus://artist/6452") {
		t.Fatal("expected orpheus link to be recognized")
	}
	if a.route.page == pageArtist {
		t.Fatal("cold-start link applied before startup settled")
	}
	a.signedIn(nil)
	if a.route != (route{page: pageArtist, ref: neteaseRef(6452)}) {
		t.Fatalf("after signedIn route = %+v, want artist 6452", a.route)
	}

	// Song playback from PC web base64 payload.
	songLink := "orpheus://" + base64.StdEncoding.EncodeToString([]byte(`{"type":"song","id":186016,"cmd":"play"}`))
	a.settingsView.open = true
	a.openOrpheusLink(songLink)
	if a.settingsView.open {
		t.Fatal("opening orpheus link did not close settings overlay")
	}
	pump.waitUntil(t, func() bool { return a.pl.Current() != nil && a.pl.Current().ID == "186016" })
	if detailsCalls.Load() != 1 {
		t.Fatalf("trackDetails calls = %d, want 1", detailsCalls.Load())
	}

	// Playlist open + play marks playlistPlay so it plays once loaded.
	a.openOrpheusLink("orpheus://playlist/3778678?cmd=play")
	if a.route != (route{page: pagePlaylist, ref: neteaseRef(3778678)}) {
		t.Fatalf("playlist route = %+v, want playlist 3778678", a.route)
	}
	if !a.wantsPlaylist(neteaseRef(3778678)) {
		t.Fatal("playlist play link did not register pending play request")
	}

	// User and podcast links navigate to their pages.
	a.openOrpheusLink("orpheus://nm/user/home?id=42")
	if a.route != (route{page: pageUser, ref: neteaseRef(42)}) {
		t.Fatalf("user route = %+v, want user 42", a.route)
	}
	a.openOrpheusLink("orpheus://djradio/99")
	if a.route != (route{page: pagePodcast, ref: neteaseRef(99)}) {
		t.Fatalf("podcast route = %+v, want podcast 99", a.route)
	}

	// Unsupported and program links report a toast instead of crashing.
	a.toast = ""
	a.openOrpheusLink("orpheus://program/12345")
	if a.toast == "" {
		t.Fatal("expected toast for unsupported program link")
	}
}

// A search link used to ask the main source for an empty kind and leave
// the page blank even when the source returned songs.
func TestOrpheusSearchShowsNetEaseSongs(t *testing.T) {
	old := searchResults
	t.Cleanup(func() { searchResults = old })
	asked := make(chan route, 1)
	song := fixtureTrack(34, music.Track{Name: "Search result"})
	searchResults = func(r route, _, _ int) (music.SearchResult, error) {
		asked <- r
		return music.SearchResult{Tracks: []music.Track{song}}, nil
	}
	a := newTestApp()
	a.pluginsBooted = true
	pump := newMainPump(a)
	a.openOrpheusLink("orpheus://search?keyword=hello")
	want := route{page: pageSearch, query: "hello", kind: music.SearchTracks, ref: music.Ref{Source: music.NetEase}}
	if got := wait(t, asked, "search"); got != want {
		t.Fatalf("searched %+v, want %+v", got, want)
	}
	pump.waitUntil(t, func() bool { return a.searches[want].page.loaded })
	tt := ui.NewTester(a.view, 1200, 800)
	defer tt.Close()
	settle(tt)
	if len(a.shownTracks) != 1 || a.shownTracks[0].Ref() != song.Ref() {
		t.Fatalf("search page shows %+v, want %v", a.shownTracks, song.Ref())
	}
}

// A startup link must outlive automatic restoration, but neither it nor
// restoration may replace a song the listener chose while login was pending.
func TestOrpheusColdPlayChoice(t *testing.T) {
	isolateSessionPath(t)
	isolateResumePath(t)
	previous := newTestApp()
	previous.pl.Cue([]music.Track{fixtureTrack(1, music.Track{Name: "Previous", Duration: 180000})})
	previous.saveSession()

	old := trackDetails
	t.Cleanup(func() { trackDetails = old })
	trackDetails = func(source string, ids []string) ([]music.Track, error) {
		return []music.Track{{Source: source, ID: ids[0], Name: "Linked"}}, nil
	}
	a := newTestApp()
	pump := newMainPump(a)
	a.openOrpheusLink("orpheus://song/2")
	a.signedIn(nil)
	if cur := a.pl.Current(); cur == nil || cur.ID != "1" {
		t.Fatalf("session did not restore before link lookup finished: %+v", cur)
	}
	pump.waitUntil(t, func() bool { return a.pl.Current().ID == "2" })

	b := newTestApp()
	b.openOrpheusLink("orpheus://song/2?cmd=play")
	b.pl.PlayQueue([]music.Track{fixtureTrack(3, music.Track{Name: "Chosen"})}, 0)
	b.settingsView.open = true
	b.signedIn(nil)
	if cur := b.pl.Current(); cur == nil || cur.ID != "3" || !b.settingsView.open {
		t.Fatalf("startup interrupted the newer choice: current=%+v settings=%v", cur, b.settingsView.open)
	}

	c := newTestApp()
	c.openOrpheusLink("orpheus://playlist/4?cmd=play")
	c.requestRadio("newer")
	c.signedIn(nil)
	if c.route.page == pagePlaylist || c.wantsPlaylist(neteaseRef(4)) {
		t.Fatal("the older link superseded a later radio request")
	}
}

// Download lookups used to cancel each other and playback; only a login
// change should discard one, while the download queue handles duplicates.
func TestOrpheusIndependentDownloads(t *testing.T) {
	old := trackDetails
	t.Cleanup(func() { trackDetails = old })
	trackDetails = func(source string, ids []string) ([]music.Track, error) {
		return []music.Track{{Source: source, ID: ids[0], Name: "Song " + ids[0]}}, nil
	}
	a := newTestApp()
	a.dl.loaded = true
	q := &a.dl.queue
	q.running = &music.Track{Source: music.NetEase, ID: "100"}
	posted := make(chan func(), 6)
	a.testMain = func(fn func()) { posted <- fn }

	a.openOrpheusLink("orpheus://song/1?cmd=download")
	a.openOrpheusLink("orpheus://song/2?cmd=download")
	a.pluginsBooted = true
	a.consumeOrpheusLink()
	a.openOrpheusLink("orpheus://song/3")
	a.openOrpheusLink("orpheus://song/4?cmd=download")
	a.openOrpheusLink("orpheus://song/2?cmd=download")
	for range 5 {
		wait(t, posted, "song lookup")()
	}
	if cur := a.pl.Current(); cur == nil || cur.ID != "3" {
		t.Fatalf("download interrupted playback: %+v", cur)
	}
	if len(q.waiting) != 3 || !q.pending(neteaseRef(1).Key()) || !q.pending(neteaseRef(2).Key()) || !q.pending(neteaseRef(4).Key()) {
		t.Fatalf("queued %+v, want songs 1, 2 and 4 once each", q.waiting)
	}
	a.openOrpheusLink("orpheus://song/5?cmd=download")
	a.nextLogin()
	wait(t, posted, "stale download")()
	if q.pending(neteaseRef(5).Key()) {
		t.Fatal("download crossed a login change")
	}
}

// The album page and its play link used to fetch separate copies, so a
// successful page load could leave playback silently waiting on a failure.
func TestOrpheusAlbumSharesPageLoad(t *testing.T) {
	old := albumDetail
	t.Cleanup(func() { albumDetail = old })
	var calls atomic.Int32
	albumDetail = func(ref music.Ref) (*music.AlbumPage, error) {
		calls.Add(1)
		return &music.AlbumPage{Album: music.Album{ID: ref.ID}, Tracks: []music.Track{
			fixtureTrack(1, music.Track{Unavailable: true}),
			fixtureTrack(2, music.Track{Name: "Playable"}),
		}}, nil
	}
	a := newTestApp()
	a.pluginsBooted = true
	pump := newMainPump(a)
	const link = "orpheus://album/42?cmd=play"
	a.openOrpheusLink(link)
	a.openOrpheusLink(link)
	d := a.albums[neteaseRef(42)]
	pump.waitUntil(t, func() bool { return !d.loading && !d.counting })
	if cur := a.pl.Current(); d.album == nil || cur == nil || cur.ID != "2" || len(a.pl.Queue()) != 2 {
		t.Fatalf("loaded album=%+v, playback=%+v", d.album, cur)
	}
	a.pl.Clear()
	a.openOrpheusLink(link)
	if cur := a.pl.Current(); cur == nil || cur.ID != "2" || calls.Load() != 1 {
		t.Fatalf("cached playback=%+v after %d detail loads, want song 2 after one", cur, calls.Load())
	}
}

// Late albums may neither start playing nor report a failure over a new
// choice, while a current failure or empty album needs visible feedback.
func TestOrpheusAlbumPlaybackGuards(t *testing.T) {
	old := albumDetail
	t.Cleanup(func() { albumDetail = old })
	for _, tc := range []struct {
		name        string
		later       func(*app)
		fail, empty bool
	}{
		{name: "new song", later: func(a *app) {
			a.pl.PlayQueue([]music.Track{fixtureTrack(7, music.Track{Name: "Chosen"})}, 0)
		}},
		{name: "new login", later: (*app).nextLogin},
		{name: "superseded failure", fail: true, later: func(a *app) { a.requestRadio("newer") }},
		{name: "failed load", fail: true},
		{name: "empty album", empty: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			albumDetail = func(ref music.Ref) (*music.AlbumPage, error) {
				if tc.fail {
					return nil, errors.New("offline")
				}
				al := &music.AlbumPage{Album: music.Album{ID: ref.ID}}
				if !tc.empty {
					al.Tracks = []music.Track{fixtureTrack(1, music.Track{Name: "Album song"})}
				}
				return al, nil
			}
			a := newTestApp()
			a.pluginsBooted = true
			pump := newMainPump(a)
			a.openOrpheusLink("orpheus://album/42?cmd=play")
			d := a.albums[neteaseRef(42)]
			if tc.later != nil {
				tc.later(a)
			}
			current := a.pl.Current()
			a.toast = ""
			pump.waitUntil(t, func() bool { return !d.loading && !d.counting })
			if a.pl.Current() != current || (a.toast != "") != (tc.later == nil) {
				t.Fatalf("current=%+v, toast=%q", a.pl.Current(), a.toast)
			}
		})
	}
}

// Toggling the orpheus:// switch in Settings -> System calls register/unregister
// and updates the switch state, and Settings search finds it by "orpheus".
func TestSettingsOrpheusToggle(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("orpheus protocol toggle is Windows-only")
	}
	oldIs, oldReg, oldUnreg := orpheusIsRegistered, orpheusRegister, orpheusUnregister
	t.Cleanup(func() {
		orpheusIsRegistered, orpheusRegister, orpheusUnregister = oldIs, oldReg, oldUnreg
	})

	var registered bool
	var regCount, unregCount int
	orpheusIsRegistered = func() bool { return registered }
	orpheusRegister = func() error {
		regCount++
		registered = true
		return nil
	}
	orpheusUnregister = func() error {
		unregCount++
		registered = false
		return nil
	}

	a := newTestApp()
	a.openSettingsAt(settingsSystem)
	tt := ui.NewTester(a.view, 1200, 800)
	defer tt.Close()
	settle(tt)

	// Search by protocol name finds the row.
	a.settingsView.query = "orpheus"
	a.redraw()
	settle(tt)
	if _, ok := tt.Find("接管网易云音乐网页链接"); !ok {
		t.Fatalf("settings search for 'orpheus' did not show toggle row")
	}

	// Click turns it on, second click turns it off.
	if err := tt.Click("接管网易云音乐网页链接"); err != nil {
		t.Fatalf("click enable: %v", err)
	}
	settle(tt)
	if !registered || regCount != 1 || !a.orpheusHandled() {
		t.Fatalf("after enabling: registered=%v regCount=%d handled=%v", registered, regCount, a.orpheusHandled())
	}

	if err := tt.Click("接管网易云音乐网页链接"); err != nil {
		t.Fatalf("click disable: %v", err)
	}
	settle(tt)
	if registered || unregCount != 1 || a.orpheusHandled() {
		t.Fatalf("after disabling: registered=%v unregCount=%d handled=%v", registered, unregCount, a.orpheusHandled())
	}
}
