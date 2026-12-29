package app

import (
	"context"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/plugin"
	"github.com/nya-owo/cloudy/internal/together"
)

type stubMultiAPI struct {
	mu          sync.Mutex
	state       music.MultiRoomState
	beat        music.MultiRoomBeat
	opRes       music.MultiSongOpResult
	inv         music.MultiInvitation
	ops         []music.MultiSongOp
	operated    chan music.MultiSongOp
	left        []string
	created     int
	createdNext []string
}

func (s *stubMultiAPI) Status(context.Context) (music.MultiRoomState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, nil
}
func (s *stubMultiAPI) Create(_ context.Context, _ string, next []string, _ int64, _ []string) (music.MultiRoomState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created++
	s.createdNext = append([]string(nil), next...)
	return s.state, nil
}
func (s *stubMultiAPI) Parse(context.Context, string) (music.MultiInvitation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inv, nil
}
func (s *stubMultiAPI) Link(_ context.Context, room, inviter string) (string, error) {
	return "https://st.music.163.com/listen-together/multishare/?roomId=" + room + "&inviterUid=" + inviter + "&isFLT=false", nil
}
func (s *stubMultiAPI) Join(context.Context, string, string) (music.MultiRoomState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, nil
}
func (s *stubMultiAPI) Invite(context.Context, string, []string) error { return nil }
func (s *stubMultiAPI) Heartbeat(context.Context, string) (music.MultiRoomBeat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beat, nil
}
func (s *stubMultiAPI) Operate(_ context.Context, _ string, op music.MultiSongOp) (music.MultiSongOpResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ops = append(s.ops, op)
	if s.operated != nil {
		s.operated <- op
	}
	return s.opRes, nil
}
func (s *stubMultiAPI) Leave(_ context.Context, room string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.left = append(s.left, room)
	return nil
}

// togetherCandidate extracts multi-person share URLs with inviterUid and isFLT,
// while rejecting non-invite URLs.
func TestTogetherCandidateMultiLinks(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		isMulti bool
	}{
		{
			in:      "快来一起听 https://st.music.163.com/listen-together/multishare/?roomId=room_123&inviterUid=9988&isFLT=false&extra=1 吧",
			want:    "https://st.music.163.com/listen-together/multishare/?inviterUid=9988&isFLT=false&roomId=room_123",
			isMulti: true,
		},
		{
			in:      "https://st.music.163.com/listen-together/multishare/index.html?roomId=r-2&inviterId=77&isFLT=true",
			want:    "https://st.music.163.com/listen-together/multishare/index.html?inviterUid=77&isFLT=true&roomId=r-2",
			isMulti: true,
		},
		{
			in:      "https://st.music.163.com/listen-together/share/?roomId=r-1&inviterId=77",
			want:    "https://st.music.163.com/listen-together/share/?inviterId=77&roomId=r-1",
			isMulti: false,
		},
		{
			in:      "https://example.com/listen-together/multishare/?roomId=r-1",
			want:    "",
			isMulti: false,
		},
	}
	for _, c := range cases {
		got := togetherCandidate(c.in)
		if got != c.want {
			t.Errorf("togetherCandidate(%q) = %q, want %q", c.in, got, c.want)
		}
		if got != "" && isMultiTogetherLink(got) != c.isMulti {
			t.Errorf("isMultiTogetherLink(%q) = %v, want %v", got, isMultiTogetherLink(got), c.isMulti)
		}
	}
}

// In a multi-person room, a shareable song's menu offers 点歌到一起听 instead of
// 下一首播放, and clicking it sends MultiOpAdd.
func TestTogetherMultiSongMenu(t *testing.T) {
	api := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{
				ID: "mr1", Creator: "1", OnlineCount: 3,
				Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
			},
			Playback: &music.MultiRoomPlayback{Play: &music.MultiRoomSong{Song: "1", BizID: "b1"}, Version: 1},
		},
		opRes: music.MultiSongOpResult{OK: true, Message: "点歌成功", BizID: "b5"},
	}
	a := newTestApp()
	a.profile = &music.Account{ID: "1", Name: "我"}
	a.together.ms = together.NewMulti(api, "1", time.Now)
	if _, _, _, err := a.together.ms.Restore(); err != nil {
		t.Fatal(err)
	}
	a.together.in = true
	a.together.multi = true
	a.together.mroom = together.MultiRoom{
		ID: "mr1", Creator: "1", OnlineCount: 3,
		Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
	}

	tr := privateSong("5", "五")
	act := a.togetherAction(tr)
	if act.label != "点歌到一起听" || act.note != "3 人" {
		t.Fatalf("got %q %q, want 点歌到一起听 / 3 人", act.label, act.note)
	}
	if next := a.nextActions(tr); len(next) != 0 {
		t.Fatalf("multi room should not offer 下一首播放, got %+v", next)
	}

	done := make(chan struct{})
	prevPost := a.post
	_ = prevPost
	act.do()
	deadline := time.After(3 * time.Second)
	for {
		api.mu.Lock()
		n := len(api.ops)
		var op music.MultiSongOp
		if n > 0 {
			op = api.ops[0]
		}
		api.mu.Unlock()
		if n > 0 {
			if op.Type != music.MultiOpAdd || op.Song != "5" {
				t.Fatalf("op = %+v, want ADD song 5", op)
			}
			break
		}
		select {
		case <-deadline:
			close(done)
			t.Fatal("timed out waiting for MultiOpAdd")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Local pause in a multi-person room sets mlocalPaused without touching the
// room, and resuming jumps back to the room's live clock.
func TestTogetherMultiLocalPauseAndResume(t *testing.T) {
	now := time.Unix(1700000000, 0)
	api := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{ID: "mr1", Creator: "1", OnlineCount: 2},
			Playback: &music.MultiRoomPlayback{
				Play:       &music.MultiRoomSong{Song: "1", BizID: "b1"},
				PlayedMS:   15000,
				DurationMS: 180000,
				Version:    1,
			},
		},
	}
	a := newTestApp()
	a.profile = &music.Account{ID: "1", Name: "我"}
	a.pl.Cue([]music.Track{privateSong("1", "一")})
	a.pl.Hold(15 * time.Second)
	a.pl.SetPlaying(true)
	a.together.ms = together.NewMulti(api, "1", func() time.Time { return now })
	if _, _, _, err := a.together.ms.Restore(); err != nil {
		t.Fatal(err)
	}
	a.together.in = true
	a.together.multi = true
	a.together.mroom = together.MultiRoom{ID: "mr1", Creator: "1", OnlineCount: 2}
	a.together.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
	a.together.mtracks = map[string]music.Track{"1": privateSong("1", "一")}

	// Pause locally.
	a.pl.SetPlaying(false)
	a.togetherNoteLocal()
	if !a.together.mlocalPaused {
		t.Fatal("expected mlocalPaused to be true")
	}

	// Advance room clock by 20s, then resume sync.
	now = now.Add(20 * time.Second)
	a.togetherMultiResumeSync()
	if a.together.mlocalPaused {
		t.Fatal("expected mlocalPaused to clear on resume")
	}
	if !a.pl.Playing() || a.pl.Position() < 34*time.Second || a.pl.Position() > 36*time.Second {
		t.Fatalf("playing=%v pos=%v, want playing near 35s", a.pl.Playing(), a.pl.Position())
	}
}

// The first frame of the room used to flash half a window away from
// the avatars, before the opening animation knew the panel's size.
func TestTogetherOpensFromAvatars(t *testing.T) {
	a, _, _ := writableRoom(t)
	a.together.open = false
	a.nowPlaying = true
	a.settings.Motion, a.settings.NpCalm = "full", false
	tt := ui.NewTester(a.view, 1100, 720)
	settle(tt)
	for range 2 {
		button, ok := tt.AccessByRole(ui.RoleButton, "多人一起听：2 人在线")
		if !ok {
			t.Fatal("missing room button")
		}
		tt.ClickAt(button.Bounds.Center())
		if !a.together.open {
			t.Fatal("room did not open")
		}
		dialog, ok := tt.AccessByRole(ui.RoleDialog, "")
		if !ok || !button.Bounds.Contains(dialog.Bounds.Center()) {
			t.Fatalf("room opened at %v, away from %v", dialog.Bounds, button.Bounds)
		}
		settle(tt)
		tt.Key(0, ui.KeyEscape)
		settle(tt)
	}
}

// The start panel toggles between 双人 and 多人 when MultiTogether is available,
// and the multi-person room panel triggers like, switch, and top song actions.
func TestTogetherMultiPanelInteractions(t *testing.T) {
	api := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{
				ID: "mr1", Creator: "1", OnlineCount: 3,
				Users: []music.User{
					{ID: "1", Name: "我"},
					{ID: "2", Name: "阿梨"},
					{ID: "3", Name: "鲸落"},
				},
				Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
			},
			Playback: &music.MultiRoomPlayback{
				Play:       &music.MultiRoomSong{Song: "1", BizID: "b1"},
				Next:       []music.MultiRoomSong{{Song: "2", BizID: "b2"}},
				PlayedMS:   41000,
				DurationMS: 180000,
				Version:    2,
			},
		},
		opRes: music.MultiSongOpResult{OK: true},
	}

	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1", Name: "我"}
	tr1 := privateSong("1", "かたわれ時")
	tr2 := privateSong("2", "Citrus Love")
	a.pl.Cue([]music.Track{tr1, tr2})
	a.pl.Hold(41 * time.Second)
	a.together.s = together.New(nil, "1", time.Now)
	a.together.ms = together.NewMulti(api, "1", time.Now)
	a.together.open = true

	tt := ui.NewTester(a.view, 1100, 720)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	// Toggle mode segment to 多人.
	if _, ok := tt.Find("多人"); !ok {
		t.Fatal("missing 多人 segment in start panel")
	}
	tt.Click("多人")
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if a.together.createMode != 1 {
		t.Fatalf("createMode = %d, want 1", a.together.createMode)
	}

	if dir := os.Getenv("NM_MULTI_FRAMES"); dir != "" {
		save := func(name string) {
			f, _ := os.Create(filepath.Join(dir, name+".png"))
			png.Encode(f, tt.Image())
			f.Close()
		}
		save("multi-start-light")
		tt.SetDark(true)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		save("multi-start-dark")
		tt.SetDark(false)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
	}

	// Switch to active multi-person room state and test room controls.
	if _, _, _, err := a.together.ms.Restore(); err != nil {
		t.Fatal(err)
	}
	a.together.in = true
	a.together.multi = true
	a.together.mroom = together.MultiRoom{
		ID: "mr1", Creator: "1", OnlineCount: 3,
		Members: []music.User{
			{ID: "1", Name: "我"},
			{ID: "2", Name: "阿梨"},
			{ID: "3", Name: "鲸落"},
		},
		Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
	}
	a.together.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
	a.together.mqueue = []music.MultiRoomSong{{Song: "2", BizID: "b2"}}
	a.together.mtracks = map[string]music.Track{"1": tr1, "2": tr2}
	a.together.since = time.Now().Add(-12 * time.Minute)
	a.together.songs = 4
	a.together.invite = &roomInvite{
		gen:  a.together.gen,
		room: "mr1",
		user: "1",
		link: "https://st.music.163.com/listen-together/multishare/?roomId=mr1&inviterUid=1&isFLT=false",
		done: true,
	}
	a.redraw()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	if dir := os.Getenv("NM_MULTI_FRAMES"); dir != "" {
		save := func(name string) {
			f, _ := os.Create(filepath.Join(dir, name+".png"))
			png.Encode(f, tt.Image())
			f.Close()
		}
		save("multi-room-light")
		tt.SetDark(true)
		tt.Frame()
		save("multi-room-dark")
		tt.SetDark(false)
		tt.Frame()
	}

	// Click 顶歌 and verify MultiOpTop is sent.
	if _, ok := tt.Find("顶歌"); !ok {
		t.Fatal("missing 顶歌 button in multi-person room panel")
	}
	tt.Click("顶歌")
	tt.Frame()
	deadline := time.After(3 * time.Second)
	for {
		api.mu.Lock()
		n := len(api.ops)
		var op music.MultiSongOp
		if n > 0 {
			op = api.ops[0]
		}
		api.mu.Unlock()
		if n > 0 {
			if op.Type != music.MultiOpTop || op.Song != "2" || op.BizID != "b2" {
				t.Fatalf("got op %+v, want TOP song 2 biz b2", op)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for MultiOpTop")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// In development builds, CLOUDY_DEV_NETEASE_PLUGIN loads the unsigned local
// NetEase plugin ahead of the bundled copy and exposes MultiTogether.
func TestDiscoverDevNetEasePlugin(t *testing.T) {
	var devDir string
	for _, cand := range []string{
		os.Getenv("CLOUDY_DEV_NETEASE_PLUGIN"),
		filepath.Join("..", "..", "..", "cloudy-netease", "dist", "plugin"),
		filepath.Join("..", "..", "dev", "cloudy-netease-multi"),
	} {
		if cand == "" {
			continue
		}
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(abs, "plugin.json")); err == nil {
			devDir = abs
			break
		}
	}
	if devDir == "" {
		t.Skip("local multi-together NetEase plugin absent (build ../cloudy-netease or set CLOUDY_DEV_NETEASE_PLUGIN)")
	}
	t.Setenv("CLOUDY_DEV_NETEASE_PLUGIN", devDir)

	dir := t.TempDir()
	data := t.TempDir()
	if err := bundledNetEase.Settle(dir, true); err != nil {
		t.Fatal(err)
	}
	reg := &music.Sources{}
	installed, err := discoverPlugins(dir, data, plugin.Host{
		Sources: reg,
		Secrets: &memorySecrets{},
	})
	if err != nil {
		t.Fatalf("discoverPlugins: %v", err)
	}
	t.Cleanup(func() {
		for _, p := range installed {
			p.Close()
		}
	})
	p := installed[music.NetEase]
	if p == nil {
		t.Fatal("dev NetEase plugin was not registered")
	}
	if p.Ext().MultiTogether == nil {
		t.Fatal("dev NetEase plugin missing MultiTogether extension (fell back to bundled?)")
	}
	src, err := reg.Of(music.Ref{Source: music.NetEase})
	if err != nil || src != p {
		t.Fatalf("registry source = %v (err %v), want dev plugin %v", src, err, p)
	}
}

// Creating a room used to erase the queue even before the server answered.
func TestTogetherMultiCreateClearsOtherTracks(t *testing.T) {
	api := &stubMultiAPI{}
	a := newTestApp()
	a.profile = &music.Account{ID: "1", Name: "我"}
	tr1 := privateSong("1", "一")
	tr2 := privateSong("2", "二")
	tr3 := privateSong("3", "三")
	a.pl.Cue([]music.Track{tr1, tr2, tr3})
	a.together.ms = together.NewMulti(api, "1", time.Now)

	a.pl.Hold(12 * time.Second)
	a.togetherMultiCreate(&tr2, "")
	checkOriginal := func() {
		t.Helper()
		q := a.pl.Queue()
		if len(q) != 3 || q[0].ID != "1" || q[1].ID != "2" || q[2].ID != "3" || a.pl.Current().ID != "1" || !a.pl.Playing() || a.pl.Position() != 12*time.Second {
			t.Fatalf("original playback lost: queue=%v current=%v position=%v", q, a.pl.Current(), a.pl.Position())
		}
	}
	checkOriginal()
	deadline := time.After(3 * time.Second)
	for {
		api.mu.Lock()
		n, next := api.created, api.createdNext
		api.mu.Unlock()
		if n > 0 {
			if len(next) != 0 {
				t.Fatalf("created nextSongs = %v, want empty", next)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for Create")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// A windowless app drops posts; deliver the result on this test's main thread.
	a.togetherMultiCreated(0, tr2, "", together.MultiRoom{}, nil, context.DeadlineExceeded, false)
	checkOriginal()
	if a.together.busy != "" || a.inTogether() {
		t.Fatal("failed creation left the room active or busy")
	}
	a.togetherMultiCreated(0, tr2, "friend", together.MultiRoom{ID: "r"}, &together.MultiFollow{Play: music.MultiRoomSong{Song: "2"}}, nil, false)
	defer a.togetherStop()
	if q := a.pl.Queue(); len(q) != 1 || q[0].ID != "2" || a.pl.Current().ID != "2" {
		t.Fatalf("confirmed room queue = %v", q)
	}
}

// Non-hosts cannot switch, seek, or top songs in a multi-person room, and the
// UI hides host-only controls; hosts can switch via the room but still cannot seek.
func TestTogetherMultiHostVsGuestPermissions(t *testing.T) {
	api := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{
				ID: "mr1", Creator: "1", OnlineCount: 2,
				Users:      []music.User{{ID: "1", Name: "房主"}, {ID: "2", Name: "听众"}},
				Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
			},
			Playback: &music.MultiRoomPlayback{
				Play:       &music.MultiRoomSong{Song: "1", BizID: "b1"},
				Next:       []music.MultiRoomSong{{Song: "2", BizID: "b2"}},
				PlayedMS:   30000,
				DurationMS: 180000,
				Version:    1,
			},
		},
		opRes: music.MultiSongOpResult{OK: true},
	}

	// Guest (account 2, room creator 1).
	guest := newTestApp()
	guest.settings = defaultSettings()
	guest.profile = &music.Account{ID: "2", Name: "听众"}
	tr1 := privateSong("1", "一")
	tr2 := privateSong("2", "二")
	guest.pl.Cue([]music.Track{tr1, tr2})
	guest.pl.Hold(30 * time.Second)
	guest.together.ms = together.NewMulti(api, "2", time.Now)
	if _, _, _, err := guest.together.ms.Restore(); err != nil {
		t.Fatal(err)
	}
	guest.together.in = true
	guest.together.multi = true
	guest.together.mroom = together.MultiRoom{
		ID: "mr1", Creator: "1", OnlineCount: 2,
		Members:    []music.User{{ID: "1", Name: "房主"}, {ID: "2", Name: "听众"}},
		Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
	}
	guest.together.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
	guest.together.mqueue = []music.MultiRoomSong{{Song: "2", BizID: "b2"}}
	guest.together.mtracks = map[string]music.Track{"1": tr1, "2": tr2}
	guest.together.open = true

	if guest.togetherMultiIsHost() || guest.togetherMultiCanSwitch() {
		t.Fatal("guest should not have host switch permissions")
	}
	if !guest.togetherMultiCanTop() {
		t.Fatal("guest should be allowed to top songs when server permission grants TopSong")
	}
	// Seek and Next are blocked for guest.
	guest.controlSeek(90 * time.Second)
	guest.seekBy(10 * time.Second)
	if guest.pl.Position() != 30*time.Second {
		t.Fatalf("guest seek moved position to %v, want 30s", guest.pl.Position())
	}
	guest.controlNext()
	if guest.pl.Current().ID != "1" {
		t.Fatalf("guest Next changed track to %s", guest.pl.Current().ID)
	}
	api.mu.Lock()
	if len(api.ops) != 0 {
		api.mu.Unlock()
		t.Fatalf("guest Next sent ops: %+v", api.ops)
	}
	api.mu.Unlock()

	tt := ui.NewTester(guest.view, 1100, 720)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find("切歌"); ok {
		t.Fatal("guest should not see 切歌 button")
	}
	if _, ok := tt.Find("顶歌"); !ok {
		t.Fatal("guest should see 顶歌 button when Permission.TopSong is true")
	}
	if _, ok := tt.Find("点赞"); !ok {
		t.Fatal("guest should still see 点赞 button")
	}
	// Non-host clicking 顶歌 sends MultiOpTop when permitted.
	tt.Click("顶歌")
	tt.Frame()
	deadlineTop := time.After(3 * time.Second)
	for {
		api.mu.Lock()
		n := len(api.ops)
		var op music.MultiSongOp
		if n > 0 {
			op = api.ops[0]
		}
		api.mu.Unlock()
		if n > 0 {
			if op.Type != music.MultiOpTop || op.Song != "2" || op.BizID != "b2" {
				t.Fatalf("guest Top op = %+v, want TOP song 2 biz b2", op)
			}
			break
		}
		select {
		case <-deadlineTop:
			t.Fatal("timed out waiting for guest MultiOpTop")
		case <-time.After(10 * time.Millisecond):
		}
	}
	api.mu.Lock()
	api.ops = nil
	api.mu.Unlock()
	guest.together.busy = ""

	// Revoking server TopSong permission hides 顶歌 for non-host.
	guest.together.mroom.Permission.TopSong = false
	guest.redraw()
	tt.Frame()
	if guest.togetherMultiCanTop() {
		t.Fatal("guest should not have top permission when TopSong is false")
	}
	if _, ok := tt.Find("顶歌"); ok {
		t.Fatal("guest should not see 顶歌 button when TopSong is false")
	}
	guest.together.mroom.Permission.TopSong = true

	// Clicking a row in the queue drawer as a guest must not panic or switch tracks.
	guest.together.open = false
	guest.more.queue.open = true
	guest.redraw()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find("清空待播"); ok {
		t.Fatal("multi room queue should hide 清空待播")
	}
	if _, ok := tt.Find("二"); ok {
		tt.Click("二")
		tt.Frame()
	}
	if guest.pl.Current().ID != "1" {
		t.Fatalf("clicking queue row as guest switched track to %s", guest.pl.Current().ID)
	}

	// Host (account 1, room creator 1): cannot seek, but Next sends MultiOpSwitch.
	host := newTestApp()
	host.profile = &music.Account{ID: "1", Name: "房主"}
	host.pl.Cue([]music.Track{tr1, tr2})
	host.pl.Hold(30 * time.Second)
	host.together.ms = together.NewMulti(api, "1", time.Now)
	if _, _, _, err := host.together.ms.Restore(); err != nil {
		t.Fatal(err)
	}
	host.together.in = true
	host.together.multi = true
	host.together.mroom = guest.together.mroom
	host.together.mcur = guest.together.mcur
	host.together.mqueue = guest.together.mqueue
	host.together.mtracks = guest.together.mtracks

	if !host.togetherMultiIsHost() || !host.togetherMultiCanSwitch() || !host.togetherMultiCanTop() {
		t.Fatal("host should have switch and top permissions")
	}
	host.controlSeek(90 * time.Second)
	host.seekBy(10 * time.Second)
	if host.pl.Position() != 30*time.Second {
		t.Fatalf("host seek moved position to %v in multi room, want 30s", host.pl.Position())
	}
	host.controlNext()
	deadline := time.After(3 * time.Second)
	for {
		api.mu.Lock()
		n := len(api.ops)
		var op music.MultiSongOp
		if n > 0 {
			op = api.ops[0]
		}
		api.mu.Unlock()
		if n > 0 {
			if op.Type != music.MultiOpSwitch || op.Vote || op.Song != "1" || op.BizID != "b1" {
				t.Fatalf("host Next op = %+v, want SWITCH song 1 biz b1", op)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for host MultiOpSwitch")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Both host and guest in a multi-person room cannot directly play songs from
// playlists, replace the queue, or click queued songs to jump/auto-top+switch.
func TestTogetherMultiBlocksDirectPlayAndRecommends(t *testing.T) {
	for _, isHost := range []bool{true, false} {
		api := &stubMultiAPI{
			state: music.MultiRoomState{
				Room: &music.MultiRoom{
					ID: "mr1", Creator: "1", OnlineCount: 2,
					Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
				},
				Playback: &music.MultiRoomPlayback{
					Play: &music.MultiRoomSong{Song: "1", BizID: "b1"},
					Next: []music.MultiRoomSong{{Song: "2", BizID: "b2"}},
				},
			},
			opRes: music.MultiSongOpResult{OK: true},
		}
		me := "2"
		if isHost {
			me = "1"
		}
		a := newTestApp()
		a.profile = &music.Account{ID: me, Name: "Me"}
		tr1 := privateSong("1", "一")
		tr2 := privateSong("2", "二")
		tr9 := privateSong("9", "九")
		a.pl.Cue([]music.Track{tr1, tr2})
		a.together.ms = together.NewMulti(api, me, time.Now)
		if _, _, _, err := a.together.ms.Restore(); err != nil {
			t.Fatal(err)
		}
		a.together.in = true
		a.together.multi = true
		a.together.mroom = together.MultiRoom{
			ID: "mr1", Creator: "1", OnlineCount: 2,
			Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
		}
		a.together.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
		a.together.mqueue = []music.MultiRoomSong{{Song: "2", BizID: "b2"}}

		// Whole-playlist play is blocked for both host and guest.
		a.playList([]music.Track{tr9}, false)
		if a.pl.Current().ID != "1" {
			t.Fatalf("host=%v: playList replaced current track with %s", isHost, a.pl.Current().ID)
		}

		// Picking a track from a playlist recommends (ADD) it instead of playing locally.
		a.playPicked([]music.Track{tr9}, 0)
		if a.pl.Current().ID != "1" {
			t.Fatalf("host=%v: playPicked replaced current track with %s", isHost, a.pl.Current().ID)
		}
		deadline := time.After(3 * time.Second)
		for {
			api.mu.Lock()
			n := len(api.ops)
			var op music.MultiSongOp
			if n > 0 {
				op = api.ops[0]
			}
			api.mu.Unlock()
			if n > 0 {
				if op.Type != music.MultiOpAdd || op.Song != "9" {
					t.Fatalf("host=%v: playPicked op = %+v, want ADD song 9", isHost, op)
				}
				break
			}
			select {
			case <-deadline:
				t.Fatalf("host=%v: timed out waiting for MultiOpAdd", isHost)
			case <-time.After(10 * time.Millisecond):
			}
		}

		// Clear busy so queue/wall jump checks can run cleanly.
		a.together.busy = ""
		// 选歌 wall, wall search, mini queue, queue row and automation play_queue_item
		// must neither jump locally nor auto-send TOP or SWITCH, even for the host.
		if !a.togetherMultiJumpQueue() {
			t.Fatalf("host=%v: togetherMultiJumpQueue returned false", isHost)
		}
		a.wallState.find = wallFind{open: true, found: []int{1}, at: 0}
		a.playWallFound()
		if a.wallState.find.open {
			t.Fatalf("host=%v: playWallFound did not close search", isHost)
		}
		a.miniQueuePlay(miniQueueSong{at: 1, key: tr2.Key(), name: tr2.Name}, false)
		idx := 1
		if err := a.automationAction(automationRequest{Action: "play_queue_item", Index: &idx}); err == nil {
			t.Fatalf("host=%v: play_queue_item should be rejected in multi room", isHost)
		}
		a.more.queue.open = true
		tt := ui.NewTester(a.view, 1100, 720)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if err := tt.Click("二"); err != nil {
			t.Fatalf("host=%v: click queue row 二: %v", isHost, err)
		}
		tt.Frame()
		if a.pl.Current().ID != "1" {
			t.Fatalf("host=%v: clicking queued song jumped locally to %s", isHost, a.pl.Current().ID)
		}
		if a.together.busy != "" {
			t.Fatalf("host=%v: clicking queued song started room op (%q)", isHost, a.together.busy)
		}
		api.mu.Lock()
		gotOps := len(api.ops)
		api.mu.Unlock()
		if gotOps != 1 {
			t.Fatalf("host=%v: clicking queued song sent extra ops: %+v", isHost, api.ops)
		}
	}
}

// Setting CLOUDY_DEV_NETEASE_PLUGIN must only exempt the explicitly loaded dev
// plugin directory, never weakening claimsNetEase for installed unsigned plugins.
func TestDiscoverDevNetEasePluginDoesNotWeakenInstalledGate(t *testing.T) {
	t.Setenv("CLOUDY_DEV_NETEASE_PLUGIN", filepath.Join(t.TempDir(), "missing-dev-plugin"))
	var m plugin.Manifest
	m.Cloudy.Claims = accountSource()
	if claimsNetEase(music.Info{ID: accountSource(), Official: false}, m) {
		t.Fatal("claimsNetEase accepted unsigned manifest just because CLOUDY_DEV_NETEASE_PLUGIN was set")
	}
	dir := t.TempDir()
	pluginFolder(t, filepath.Join(dir, accountSource()))
	v := testPluginSecrets{}
	h := plugin.Host{Sources: &music.Sources{}, Secrets: pluginSecrets{v}}
	installed, err := discoverPlugins(dir, t.TempDir(), h)
	if err != nil {
		t.Fatalf("discoverPlugins: %v", err)
	}
	if p := installed[accountSource()]; p != nil {
		defer p.Close()
	}
	if src, err := h.Sources.Of(accountRef("")); err == nil || len(v) != 0 {
		t.Fatalf("unsigned installed impostor claimed netease route or secrets: src=%v secrets=%v", src, v)
	}
}

// A full multi-person room panel (queued songs, four invite friends, and the
// local-pause banner) keeps the leave action reachable inside an 880x580 window.
func TestTogetherMultiSmallWindowLeaveReachable(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1", Name: "房主"}
	s := &a.together
	s.in, s.multi, s.open, s.mlocalPaused = true, true, true, true
	s.since = time.Now().Add(-3 * time.Minute)
	s.songs = 2
	s.mroom = together.MultiRoom{
		ID: "mr-small", Creator: "1", OnlineCount: 3,
		Members:    []music.User{{ID: "1", Name: "房主"}, {ID: "2", Name: "朋友一"}, {ID: "3", Name: "朋友二"}},
		Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
	}
	s.invite = &roomInvite{room: "mr-small", user: "1", link: "https://st.music.163.com/listen-together/multishare/?roomId=mr-small", done: true}
	s.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
	s.mtracks = map[string]music.Track{"1": privateSong("1", "正在播放的歌曲")}
	a.pl.Cue([]music.Track{s.mtracks["1"]})
	for n := 2; n <= 7; n++ {
		id := string(rune('0' + n))
		s.mtracks[id] = privateSong(id, "待播歌曲 "+id)
		s.mqueue = append(s.mqueue, music.MultiRoomSong{Song: id, BizID: "b" + id})
	}
	s.friends = []music.User{
		{ID: "10", Name: "好友一"},
		{ID: "11", Name: "好友二"},
		{ID: "12", Name: "好友三"},
		{ID: "13", Name: "好友四"},
	}

	const winW, winH = 880, 580
	tt := ui.NewTester(a.view, winW, winH)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	leave, ok := tt.Find("退出多人一起听")
	if !ok {
		t.Fatal("退出多人一起听 button not found")
	}
	if leave.Y < 0 || leave.Y+leave.H > winH {
		t.Fatalf("退出多人一起听 outside 880x580 window: rect=%+v", leave)
	}
	if dir := os.Getenv("NM_MULTI_FRAMES"); dir != "" {
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, "small-880x580-dark-"+map[bool]string{false: "false", true: "true"}[dark]+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// When the server ends a room while an operation is in flight, togetherLeft
// clears busy so future room creation is not permanently blocked.
func TestTogetherLeftClearsBusyOnServerEnd(t *testing.T) {
	api := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{ID: "mr2", Creator: "1", OnlineCount: 1},
		},
	}
	a := newTestApp()
	a.profile = &music.Account{ID: "1", Name: "Me"}
	tr := privateSong("1", "一")
	a.pl.Cue([]music.Track{tr})
	a.together.ms = together.NewMulti(api, "1", time.Now)
	a.together.in = true
	a.together.multi = true
	a.together.busy = "op"

	a.togetherLeft(togetherEnd{partner: "多人一起听", left: true})
	if a.together.busy != "" {
		t.Fatalf("together.busy = %q after togetherLeft, want empty", a.together.busy)
	}
	a.togetherMultiCreate(&tr, "")
	if a.together.busy != "create" {
		t.Fatalf("togetherMultiCreate did not start after togetherLeft, busy=%q", a.together.busy)
	}
}

type stubPlaylistSource struct {
	music.Source
	unblock chan struct{}
	done    chan struct{}
	tracks  []music.Track
}

func (s *stubPlaylistSource) Info() music.Info     { return music.Info{ID: accountSource(), Name: "Stub"} }
func (s *stubPlaylistSource) Can(what string) bool { return what == "playlist" }
func (s *stubPlaylistSource) Ext() *music.Ext      { return nil }
func (s *stubPlaylistSource) Playlist(_ context.Context, _ string) (*music.Playlist, error) {
	<-s.unblock
	defer close(s.done)
	return &music.Playlist{Tracks: s.tracks}, nil
}

// Batch queue additions and in-flight queuePlaylist loads must not mutate the
// local queue while the listener is in a multi-person room.
func TestTogetherMultiBlocksBatchQueueAdd(t *testing.T) {
	a := newTestApp()
	tr1 := privateSong("1", "一")
	tr2 := privateSong("2", "二")
	tr3 := privateSong("3", "三")
	a.pl.Cue([]music.Track{tr1})

	// Test an in-flight queuePlaylist started before entering a multi room.
	unblock := make(chan struct{})
	done := make(chan struct{})
	origSources := sources
	reg := &music.Sources{}
	reg.Set(&stubPlaylistSource{unblock: unblock, done: done, tracks: []music.Track{tr2, tr3}})
	sources = reg
	defer func() { sources = origSources }()

	a.queuePlaylist(accountRef("p1"))
	a.together.in, a.together.multi = true, true
	close(unblock)
	<-done
	a.addAllToQueue([]music.Track{tr2, tr3})
	if got := len(a.pl.Queue()); got != 1 {
		t.Fatalf("multi room queue mutated by batch add: len=%d, want 1", got)
	}
}

type stubMultiOnlySource struct {
	music.Source
	ext music.Ext
}

func (s *stubMultiOnlySource) Info() music.Info {
	return music.Info{ID: accountSource(), Name: "MultiOnly"}
}
func (s *stubMultiOnlySource) Can(string) bool { return false }
func (s *stubMultiOnlySource) Ext() *music.Ext { return &s.ext }

// A source plugin implementing only MultiTogether (without two-person Together)
// still exposes song menu entry, automation actions, and defaults to multi mode.
func TestTogetherMultiOnlySourceCapabilities(t *testing.T) {
	api := &stubMultiAPI{}
	multiSrc := &stubMultiOnlySource{ext: music.Ext{MultiTogether: api}}
	origSources := sources
	reg := &music.Sources{}
	reg.Set(multiSrc)
	sources = reg
	defer func() { sources = origSources }()

	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1", Name: "Me"}
	tr := privateSong("1", "一")
	a.pl.Cue([]music.Track{tr})
	a.together.ms = together.NewMulti(api, "1", time.Now)

	if a.hasTwoTogether() || !a.hasMultiTogether() || !a.hasAnyTogether() || !a.togetherUseMulti() {
		t.Fatal("multi-only predicates did not match")
	}

	// Song menu includes 一起听….
	foundMenu := false
	for _, group := range a.songActions(&tr, music.Ref{}) {
		for _, act := range group {
			if act.label == "一起听…" {
				foundMenu = true
			}
		}
	}
	if !foundMenu {
		t.Fatal("songActions omitted 一起听… for multi-only source")
	}

	// Automation needs accept multi-only account source for all together actions.
	src := automationSrc{id: accountSource(), src: multiSrc, ext: multiSrc.ext}
	for _, cmd := range []string{"together_open", "together_create", "together_join", "together_leave"} {
		if !automationNeeds[cmd](src) {
			t.Fatalf("automationNeeds[%q] returned false for multi-only source", cmd)
		}
	}

	// Start panel hides the two-person/multi switcher and creates a multi room.
	a.together.open, a.together.song = true, &tr
	tt := ui.NewTester(a.view, 1100, 720)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if _, ok := tt.Find("一起听模式"); ok {
		t.Fatal("multi-only source should not show 双人/多人 mode switcher")
	}
	tt.Click("复制邀请链接")
	tt.Frame()
	deadline := time.After(3 * time.Second)
	for {
		api.mu.Lock()
		n := api.created
		api.mu.Unlock()
		if n > 0 {
			break
		}
		select {
		case <-deadline:
			t.Fatal("timed out waiting for multi-only create")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

type stubSocialAPI struct {
	music.Social
	users map[string]music.User
	asked chan string
}

func (s *stubSocialAPI) User(_ context.Context, id string) (*music.User, error) {
	if s.asked != nil {
		s.asked <- id
	}
	u, ok := s.users[id]
	if !ok {
		return nil, music.ErrUnavailable
	}
	return &u, nil
}

// Multi-person room panel and queue drawer display who requested each song (me,
// an online or departed friend, or a lazily resolved user) or "系统推荐".
func TestTogetherMultiSongRequesterDisplay(t *testing.T) {
	social := &stubSocialAPI{
		users: map[string]music.User{"99": {ID: "99", Name: "远方好友"}},
		asked: make(chan string, 4),
	}
	origSources := sources
	reg := &music.Sources{}
	reg.Set(&stubMultiOnlySource{ext: music.Ext{Social: social}})
	sources = reg
	defer func() { sources = origSources }()

	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1", Name: "房主"}
	tr1 := privateSong("1", "晴天")
	tr1.Artists = []music.Artist{{Name: "周杰伦"}}
	tr2 := privateSong("2", "七里香")
	tr2.Artists = []music.Artist{{Name: "周杰伦"}}
	tr3 := privateSong("3", "夜曲")
	tr3.Artists = []music.Artist{{Name: "周杰伦"}}
	tr4 := privateSong("4", "稻香")
	tr4.Artists = []music.Artist{{Name: "周杰伦"}}
	tr5 := privateSong("5", "花海")
	tr5.Artists = []music.Artist{{Name: "周杰伦"}}

	s := &a.together
	s.in, s.multi, s.open = true, true, true
	s.since = time.Now().Add(-15 * time.Minute)
	s.songs = 4
	s.since = time.Now().Add(-2 * time.Minute)
	s.mroom = together.MultiRoom{
		ID: "mr-rcmd", Creator: "1", OnlineCount: 2,
		Members:    []music.User{{ID: "1", Name: "房主"}, {ID: "2", Name: "小明"}},
		Requesters: []music.User{{ID: "3", Name: "小红"}},
		Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
	}
	s.invite = &roomInvite{room: "mr-rcmd", user: "1", link: "https://st.music.163.com/listen-together/multishare/?roomId=mr-rcmd", done: true}
	s.mtracks = map[string]music.Track{"1": tr1, "2": tr2, "3": tr3, "4": tr4, "5": tr5}
	s.mcur = music.MultiRoomSong{Song: "1", BizID: "b1", RcmdUID: "1"}
	s.mqueue = []music.MultiRoomSong{
		{Song: "2", BizID: "b2", RcmdUID: "2"},
		{Song: "3", BizID: "b3", RcmdUID: "3"},
		{Song: "4", BizID: "b4", System: true},
		{Song: "5", BizID: "b5", RcmdUID: "99"},
	}
	a.togetherMultiRememberRoom(s.mroom)
	a.togetherMultiRememberSongs(s.mcur, s.mqueue)
	a.pl.Cue([]music.Track{tr1, tr2, tr3, tr4, tr5})

	if got := a.togetherMultiSongSource(s.mcur); got != "我点的" {
		t.Fatalf("current song source = %q, want 我点的", got)
	}
	if got := a.togetherMultiSongSource(s.mqueue[0]); got != "小明 点的" {
		t.Fatalf("online peer source = %q, want 小明 点的", got)
	}
	if got := a.togetherMultiSongSource(s.mqueue[1]); got != "小红 点的" {
		t.Fatalf("departed requester source = %q, want 小红 点的", got)
	}
	if got := a.togetherMultiSongSource(s.mqueue[2]); got != "系统推荐" {
		t.Fatalf("system song source = %q, want 系统推荐", got)
	}
	if got := a.togetherMultiSongSource(s.mqueue[3]); got != "好友点的" {
		t.Fatalf("unresolved requester fallback = %q, want 好友点的", got)
	}

	// Verify unknown requester 99 triggered a Social.User lookup, stale gen is dropped,
	// and matching gen updates the displayed name.
	select {
	case uid := <-social.asked:
		if uid != "99" {
			t.Fatalf("Social.User asked for %q, want 99", uid)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Social.User lookup for unknown requester 99")
	}
	a.togetherMultiUserResolved(s.gen-1, music.User{ID: "99", Name: "过期昵称"})
	if got := a.togetherMultiSongSource(s.mqueue[3]); got != "好友点的" {
		t.Fatalf("stale gen updated requester: %q", got)
	}
	a.togetherMultiUserResolved(s.gen, music.User{ID: "99", Name: "远方好友"})
	if got := a.togetherMultiSongSource(s.mqueue[3]); got != "远方好友 点的" {
		t.Fatalf("resolved requester = %q, want 远方好友 点的", got)
	}

	// Render both the room panel and the queue drawer in light & dark themes.
	tt := ui.NewTester(a.view, 1100, 720)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if dir := os.Getenv("NM_MULTI_FRAMES"); dir != "" {
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, "rcmd-room-dark-"+map[bool]string{false: "false", true: "true"}[dark]+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		s.open = false
		a.more.queue.open = true
		a.redraw()
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, "rcmd-queue-dark-"+map[bool]string{false: "false", true: "true"}[dark]+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Like and top-song are one-shot per song instance (BizID): once done (or
// refused as already up'd), their buttons become disabled and ignore repeat
// clicks until the room switches to a new song instance.
func TestTogetherMultiLikeAndTopOncePerSong(t *testing.T) {
	api := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{
				ID: "mr-once", Creator: "1", OnlineCount: 2,
				Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
			},
			Playback: &music.MultiRoomPlayback{
				Play: &music.MultiRoomSong{Song: "1", BizID: "b1"},
				Next: []music.MultiRoomSong{{Song: "2", BizID: "b2"}, {Song: "3", BizID: "b3"}},
			},
		},
		opRes: music.MultiSongOpResult{OK: true},
	}
	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "2", Name: "听众"}
	s := &a.together
	s.ms = together.NewMulti(api, "2", time.Now)
	if _, _, _, err := s.ms.Restore(); err != nil {
		t.Fatal(err)
	}
	s.in, s.multi, s.open = true, true, true
	s.since = time.Now()
	s.mroom = together.MultiRoom{
		ID: "mr-once", Creator: "1", OnlineCount: 2,
		Members:    []music.User{{ID: "1", Name: "房主"}, {ID: "2", Name: "听众"}},
		Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: false, TopSong: true},
	}
	s.invite = &roomInvite{room: "mr-once", user: "2", link: "https://st.music.163.com/listen-together/multishare/?roomId=mr-once", done: true}
	s.mcur = music.MultiRoomSong{Song: "1", BizID: "b1", RcmdUID: "1"}
	s.mqueue = []music.MultiRoomSong{
		{Song: "2", BizID: "b2", RcmdUID: "1"},
		{Song: "3", BizID: "b3", System: true},
	}
	s.mtracks = map[string]music.Track{
		"1": privateSong("1", "WHITE OUT"),
		"2": privateSong("2", "Star Anthem"),
		"3": privateSong("3", "Beethoven 9"),
	}
	a.pl.Cue([]music.Track{s.mtracks["1"], s.mtracks["2"], s.mtracks["3"]})

	tt := ui.NewTester(a.view, 1100, 720)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	// Mark current song liked and first queued song topped.
	a.togetherMultiMarkDone(music.MultiSongOp{Type: music.MultiOpLike, Song: "1", BizID: "b1"})
	a.togetherMultiMarkDone(music.MultiSongOp{Type: music.MultiOpTop, Song: "2", BizID: "b2"})
	// Also verify server "已经 up 过了" refusal marks the song topped.
	a.togetherMultiMarkIfAlready(music.MultiSongOp{Type: music.MultiOpTop, Song: "3", BizID: "b3"}, "已经 up 过了")
	a.redraw()
	tt.Frame()

	if _, ok := tt.Find("已点赞"); !ok {
		t.Fatal("liked song should display 已点赞")
	}
	if _, ok := tt.Find("点赞"); ok {
		t.Fatal("liked song should no longer display 点赞")
	}
	if _, ok := tt.Find("已顶歌"); !ok {
		t.Fatal("topped song should display 已顶歌")
	}
	if _, ok := tt.Find("顶歌"); ok {
		t.Fatal("all topped songs should no longer display 顶歌")
	}

	// Clicking the disabled buttons or calling helpers again sends no ops.
	tt.Click("已点赞")
	tt.Click("已顶歌")
	tt.Frame()
	a.togetherMultiLikeSong()
	a.togetherMultiTopSong(s.mqueue[0])
	api.mu.Lock()
	gotOps := len(api.ops)
	api.mu.Unlock()
	if gotOps != 0 {
		t.Fatalf("repeat like/top sent %d ops, want 0", gotOps)
	}

	if dir := os.Getenv("NM_MULTI_FRAMES"); dir != "" {
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, "once-dark-"+map[bool]string{false: "false", true: "true"}[dark]+".png"))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, tt.Image())
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	// Switching to a new song instance (new BizID) re-enables 点赞.
	s.mcur = music.MultiRoomSong{Song: "1", BizID: "b1-new", RcmdUID: "1"}
	a.redraw()
	tt.Frame()
	if _, ok := tt.Find("点赞"); !ok {
		t.Fatal("new song instance should re-enable 点赞")
	}
}

type stubTwoPersonStatus struct {
	music.Together
	calls chan struct{}
}

func (s *stubTwoPersonStatus) Status(context.Context) (music.RoomState, error) {
	if s.calls != nil {
		select {
		case s.calls <- struct{}{}:
		default:
		}
	}
	return music.RoomState{
		Status: "CONNECTED",
		Room:   &music.Room{ID: "mr-restore"},
	}, nil
}

// On startup sign-in, restoring an active multi-person room checks multi status
// before two-person status so a multi room is never misrestored as two-person.
func TestTogetherSignedInRestoresMultiBeforeTwoPerson(t *testing.T) {
	multiAPI := &stubMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{
				ID: "mr-restore", Creator: "1", OnlineCount: 2,
				Users:      []music.User{{ID: "1", Name: "房主"}, {ID: "2", Name: "好友"}},
				Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
			},
			Playback: &music.MultiRoomPlayback{
				Play:       &music.MultiRoomSong{Song: "1", BizID: "b1", RcmdUID: "1"},
				Next:       []music.MultiRoomSong{{Song: "2", BizID: "b2", RcmdUID: "2"}},
				PlayedMS:   45000,
				DurationMS: 200000,
				Version:    3,
			},
		},
	}
	twoAPI := &stubTwoPersonStatus{calls: make(chan struct{}, 1)}
	origSources := sources
	reg := &music.Sources{}
	reg.Set(&stubMultiOnlySource{ext: music.Ext{Together: twoAPI, MultiTogether: multiAPI}})
	sources = reg
	defer func() { sources = origSources }()

	a := newTestApp()
	a.togetherSignedIn(&music.Account{ID: "1", Name: "房主"})

	// Multi restore should succeed without falling through to two-person Status.
	time.Sleep(80 * time.Millisecond)
	select {
	case <-twoAPI.calls:
		t.Fatal("togetherSignedIn fell through to two-person Restore despite active multi room")
	default:
	}
	if a.together.ms == nil {
		t.Fatal("expected multi session to be created")
	}
	if room, ok := a.together.ms.Room(); !ok || room.ID != "mr-restore" {
		t.Fatalf("multi session room = %+v (ok=%v), want mr-restore", room, ok)
	}
}

// friendsOf keeps all non-system conversation contacts instead of capping at
// four, and mergeFriends deduplicates across mutual follows and conversations.
func TestTogetherFriendsUncappedAndMerge(t *testing.T) {
	var convs []music.Conversation
	for i := 1; i <= 8; i++ {
		convs = append(convs, music.Conversation{
			User: music.User{ID: fmt.Sprintf("%d", 100+i), Name: fmt.Sprintf("好友%d", i)},
		})
	}
	convs = append(convs, music.Conversation{User: music.User{ID: "1", Name: "系统", System: true}})
	got := friendsOf(convs)
	if len(got) != 8 {
		t.Fatalf("friendsOf returned %d users, want all 8 non-system users", len(got))
	}
	merged := mergeFriends("101",
		[]music.User{{ID: "200", Name: "互关A"}, {ID: "102", Name: "好友2", ImageURL: "https://img/2.jpg"}},
		got,
	)
	// 101 (self) excluded; 102 deduplicated; 200 + 7 remaining = 8.
	if len(merged) != 8 || merged[0].ID != "200" || merged[1].ID != "102" || merged[1].ImageURL != "https://img/2.jpg" {
		t.Fatalf("unexpected merged friends: %+v", merged)
	}
	if filtered := filterFriends(merged, "互关"); len(filtered) != 1 || filtered[0].ID != "200" {
		t.Fatalf("filterFriends = %+v", filtered)
	}
}

// Inside a multi-person room, 邀请好友 starts collapsed by default and expands
// on click to reveal all friends (with search when >5) and marks room members.
func TestTogetherMultiFriendsCollapsedByDefault(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.Motion = "off"
	a.profile = &music.Account{ID: "1", Name: "我"}
	s := &a.together
	s.in, s.multi, s.open = true, true, true
	s.since = time.Now().Add(-15 * time.Minute)
	s.songs = 4
	s.mroom = together.MultiRoom{
		ID: "mr-friends", Creator: "2", OnlineCount: 3,
		Members: []music.User{
			{ID: "2", Name: "房主"},
			{ID: "1", Name: "我"},
			{ID: "10", Name: "已在房好友"},
		},
		Permission: music.MultiRoomPermission{AddSong: true, TopSong: true},
	}
	s.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
	s.mtracks = map[string]music.Track{"1": privateSong("1", "正在播放")}
	a.pl.Cue([]music.Track{s.mtracks["1"]})
	s.friends = []music.User{{ID: "10", Name: "已在房好友"}}
	for i := 1; i <= 6; i++ {
		s.friends = append(s.friends, music.User{ID: fmt.Sprintf("%d", 20+i), Name: fmt.Sprintf("好友%d", i)})
	}

	tt := ui.NewTester(a.view, 900, 680)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	// Collapsed by default: search box and friend entries are not rendered.
	if _, ok := tt.Find("搜索好友"); ok {
		t.Fatal("invite friends should be collapsed by default inside a room")
	}
	if _, ok := tt.Find("展开邀请好友"); !ok {
		t.Fatalf("missing collapse toggle button: %q", tt.Texts())
	}

	if dir := os.Getenv("NM_FRAMES"); dir != "" {
		save := func(name string, dark bool) {
			tt.SetDark(dark)
			a.redraw()
			tt.Advance(time.Second)
			tt.Frame()
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, tt.Image()); err != nil {
				t.Fatal(err)
			}
		}
		save("together-queue-collapsed-light.png", false)
		save("together-queue-collapsed-dark.png", true)
		tt.SetDark(false)
		a.redraw()
		tt.Frame()
	}

	// Expand on click: search input and friend rows appear, and room member is marked.
	if err := tt.Click("展开邀请好友"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if !s.friendsOpen {
		t.Fatal("expected friendsOpen=true after clicking toggle")
	}
	if _, ok := tt.Find("搜索好友"); !ok {
		t.Fatal("expected search input when >5 friends are expanded")
	}
	if _, ok := tt.Find("好友6"); !ok {
		t.Fatalf("expected all friends beyond 4 to be visible: %q", tt.Texts())
	}
	if dir := os.Getenv("NM_FRAMES"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "together-friends-expanded-light.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}

	// Collapse again clears query and hides list.
	if err := tt.Click("收起邀请好友"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if s.friendsOpen {
		t.Fatal("expected friendsOpen=false after collapsing")
	}
	if _, ok := tt.Find("搜索好友"); ok {
		t.Fatal("expected friends list to hide after collapsing")
	}
}

// The 成员 tab lists all current room listeners (host first) and clicking a
// member's avatar closes the room panel and opens their profile page.
func TestTogetherMultiMembersTabAndAvatarOpensProfile(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.Motion = "off"
	a.profile = &music.Account{ID: "1", Name: "我"}
	a.nowPlaying = true
	s := &a.together
	s.in, s.multi, s.open = true, true, true
	s.since = time.Now().Add(-15 * time.Minute)
	s.songs = 4
	s.mroom = together.MultiRoom{
		ID: "mr-members", Creator: "2", OnlineCount: 5,
		Members: []music.User{
			{ID: "3", Name: "听众乙"},
			{ID: "2", Name: "房主甲"},
			{ID: "1", Name: "我"},
			{ID: "4", Name: "听众丙"},
			{ID: "5", Name: "听众丁"},
		},
		Permission: music.MultiRoomPermission{AddSong: true, TopSong: true},
	}
	s.mcur = music.MultiRoomSong{Song: "1", BizID: "b1"}
	s.mtracks = map[string]music.Track{"1": privateSong("1", "正在播放")}
	a.pl.Cue([]music.Track{s.mtracks["1"]})

	// Host comes first, then self, then remaining members.
	ordered := a.togetherMultiAllMembers()
	if len(ordered) != 5 || ordered[0].ID != "2" || ordered[1].ID != "1" {
		t.Fatalf("unexpected member order: %+v", ordered)
	}

	tt := ui.NewTester(a.view, 900, 680)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	// Clicking the +1 overflow badge switches straight to the 成员 tab.
	if err := tt.Click("查看全部成员"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if s.chat.tab != 2 {
		t.Fatalf("chat.tab = %d, want 2 (members)", s.chat.tab)
	}
	if _, ok := tt.Find("听众丁"); !ok {
		t.Fatalf("expected 5th member in members tab: %q", tt.Texts())
	}
	if dir := os.Getenv("NM_FRAMES"); dir != "" {
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			a.redraw()
			tt.Advance(time.Second)
			tt.Frame()
			name := "together-members-light.png"
			if dark {
				name = "together-members-dark.png"
			}
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
		}
		tt.SetDark(false)
		a.redraw()
		tt.Frame()
	}

	// Clicking a member's avatar opens their profile page and closes the dialog + Now Playing.
	if err := tt.Click("查看 听众丁 的主页"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.open {
		t.Fatal("together dialog should close after navigating to a member profile")
	}
	if a.nowPlaying {
		t.Fatal("Now Playing should close when navigating to a member profile")
	}
	if a.route != (route{page: pageUser, ref: accountRef("5")}) {
		t.Fatalf("route = %+v, want pageUser for 5", a.route)
	}
}
