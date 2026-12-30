package app

import (
	"encoding/base64"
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
// not discard them; song, playlist, artist, user, and search targets route cleanly.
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

	// User, podcast, and search links navigate to their pages.
	a.openOrpheusLink("orpheus://nm/user/home?id=42")
	if a.route != (route{page: pageUser, ref: neteaseRef(42)}) {
		t.Fatalf("user route = %+v, want user 42", a.route)
	}
	a.openOrpheusLink("orpheus://djradio/99")
	if a.route != (route{page: pagePodcast, ref: neteaseRef(99)}) {
		t.Fatalf("podcast route = %+v, want podcast 99", a.route)
	}
	a.openOrpheusLink("orpheus://search?keyword=hello")
	if a.route.page != pageSearch || a.route.query != "hello" {
		t.Fatalf("search route = %+v, want search hello", a.route)
	}

	// Unsupported and program links report a toast instead of crashing.
	a.toast = ""
	a.openOrpheusLink("orpheus://program/12345")
	if a.toast == "" {
		t.Fatal("expected toast for unsupported program link")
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
