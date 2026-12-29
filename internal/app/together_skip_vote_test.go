package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/together"
)

func skipVoteRoom(t *testing.T) (*app, *stubMultiAPI, <-chan func()) {
	t.Helper()
	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "2", Name: "听众"}
	cur := music.MultiRoomSong{Song: "1", BizID: "first"}
	next := music.MultiRoomSong{Song: "1", BizID: "repeat"}
	api := &stubMultiAPI{
		state: music.MultiRoomState{Room: &music.MultiRoom{ID: "r", Creator: "1", OnlineCount: 3},
			Playback: &music.MultiRoomPlayback{Play: &cur, Next: []music.MultiRoomSong{next}, PlayedMS: 22000, DurationMS: 180000, Version: 1}},
		opRes: music.MultiSongOpResult{OK: true},
	}
	r := &a.together
	r.ms = together.NewMulti(api, a.profile.ID, time.Now)
	room, _, ok, err := r.ms.Restore()
	if !ok || err != nil {
		t.Fatalf("restore: %v", err)
	}
	r.in, r.multi, r.asked, r.chat.busy = true, true, true, true
	r.mcur, r.mqueue, r.mroom = cur, []music.MultiRoomSong{next}, room
	r.since = time.Now()
	r.invite = &roomInvite{gen: r.gen, room: "r", user: "2", link: "https://example.org/room", done: true}
	song := privateSong("1", "房间当前曲目")
	r.mtracks = map[string]music.Track{"1": song}
	a.pl.Cue([]music.Track{song, privateSong("1", "同曲再次点播")})
	a.pl.Hold(22 * time.Second)
	main := make(chan func(), 8)
	a.testMain = func(fn func()) { main <- fn }
	return a, api, main
}

func finishSkipVote(t *testing.T, a *app, main <-chan func()) {
	t.Helper()
	for a.together.busy != "" {
		drainNextMain(t, main)
	}
}

// The two explicit controls vote for the playing request once. Next and
// the media key must never turn into a vote for a guest.
func TestTogetherSkipVote(t *testing.T) {
	for _, entry := range []string{"panel", "queue", "cover", "title"} {
		t.Run(entry, func(t *testing.T) {
			a, api, main := skipVoteRoom(t)
			a.controlNext()
			a.togetherMultiMedia(mygo.MediaNext, 0)
			if a.together.busy != "" {
				t.Fatal("Next started an operation")
			}
			a.together.open = entry == "panel"
			tt := ui.NewTester(a.view, 1200, 800)
			settle(tt)
			if entry != "panel" {
				if entry == "queue" {
					if err := tt.Click("播放列表"); err != nil {
						t.Fatal(err)
					}
					settle(tt)
				}
				target := map[string]string{"queue": "房间当前曲目", "cover": "播放栏封面", "title": "播放栏歌名"}[entry]
				if err := tt.RightClick(target); err != nil {
					t.Fatal(err)
				}
				settle(tt)
			}
			if err := tt.Click("投票切歌"); err != nil {
				t.Fatal(err)
			}
			if a.together.busy == "" {
				t.Fatal("vote not sent")
			}
			a.voteToSkip(a.currentSkipVote())
			finishSkipVote(t, a, main)
			a.voteToSkip(a.currentSkipVote())
			if a.together.busy != "" || a.together.mvoted != "first" {
				t.Fatal("a confirmed vote was not remembered")
			}
			api.mu.Lock()
			defer api.mu.Unlock()
			want := music.MultiSongOp{Type: music.MultiOpSwitch, Song: "1", BizID: "first", Vote: true}
			if len(api.ops) != 1 || api.ops[0] != want {
				t.Fatalf("operations: %+v", api.ops)
			}
			if a.pl.Position() != 22*time.Second || a.pl.Current().Name != "房间当前曲目" || len(a.pl.Queue()) != 2 {
				t.Fatal("vote alone changed playback")
			}
		})
	}
}

// Only the currently playing request is eligible, even when the same track
// appears a second time or a menu stays open while the room advances.
func TestTogetherSkipVoteTarget(t *testing.T) {
	a, _, _ := skipVoteRoom(t)
	tt := ui.NewTester(a.view, 1200, 800)
	settle(tt)
	if err := tt.Click("播放列表"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if err := tt.RightClick("同曲再次点播"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !a.menu.open {
		t.Fatal("missing queue menu")
	}
	if _, ok := tt.Find("投票切歌"); ok {
		t.Fatal("could vote on a future repeat")
	}
	vote := a.skipVoteActions(a.pl.Current())
	if len(vote) != 1 {
		t.Fatal("no vote on current song")
	}
	r := &a.together
	r.mcur.BizID = "repeat"
	vote[0].do()
	r.mcur.BizID = "first"
	r.gen++
	vote[0].do()
	if r.busy != "" {
		t.Fatal("stale menu sent a vote")
	}
	r.mroom.Creator = "2"
	r.mroom.Permission.SwitchSong = true
	if a.currentSkipVote().biz != "" {
		t.Fatal("direct switch offered as a vote")
	}
	r.mroom.Creator = "1"
	if a.currentSkipVote().biz == "" {
		t.Fatal("a guest with switch permission still needs a vote")
	}
	r.mroom.Permission.SpecialOperate = true
	if a.currentSkipVote().biz != "" {
		t.Fatal("regular switch operation offered in a special room")
	}
	r.mroom.Permission.SpecialOperate = false
	r.mcur.BizID = ""
	if a.currentSkipVote().biz != "" {
		t.Fatal("vote without a request ID")
	}
}

// A refusal keeps the room's explanation and permits another attempt.
// A confirmation for the previous request cannot disable the next one.
func TestTogetherSkipVoteReply(t *testing.T) {
	a, api, main := skipVoteRoom(t)
	api.opRes = music.MultiSongOpResult{Message: "稍后再试"}
	a.voteToSkip(a.currentSkipVote())
	finishSkipVote(t, a, main)
	if a.together.mvoted != "" || a.toast != api.opRes.Message {
		t.Fatalf("refusal: %q, %q", a.together.mvoted, a.toast)
	}
	api.opRes = music.MultiSongOpResult{OK: true}
	a.voteToSkip(a.currentSkipVote())
	if a.together.busy == "" {
		t.Fatal("refusal blocked retry")
	}
	a.together.mcur.BizID = "repeat"
	finishSkipVote(t, a, main)
	if a.together.mvoted != "" {
		t.Fatal("late response marked a different request")
	}
}

// The player title keeps its normal right-click behavior outside a room.
func TestTogetherSkipVoteOutsideRoom(t *testing.T) {
	a := newTestApp()
	a.pl.Cue([]music.Track{privateSong("1", "一")})
	tt := ui.NewTester(a.view, 1200, 800)
	settle(tt)
	if err := tt.RightClick("播放栏歌名"); err != nil {
		t.Fatal(err)
	}
	if a.menu.open {
		t.Fatal("room menu opened outside a room")
	}
}

// When a vote advances to a repeat, the next request gets a fresh vote.
func TestTogetherSkipVoteAdvances(t *testing.T) {
	a, api, main := skipVoteRoom(t)
	r := &a.together
	r.mlocalPaused = true
	a.pl.SetPlaying(false)
	next := r.mqueue[0]
	api.opRes.Playback = &music.MultiRoomPlayback{Play: &next, Version: 2}
	a.voteToSkip(a.currentSkipVote())
	finishSkipVote(t, a, main)
	if r.mcur.BizID != next.BizID || r.mvoted != "" || a.pl.Playing() {
		t.Fatalf("unexpected repeat: %+v, vote %q, playing %t", r.mcur, r.mvoted, a.pl.Playing())
	}
	api.opRes.Playback = nil
	a.voteToSkip(a.currentSkipVote())
	finishSkipVote(t, a, main)
	if r.mvoted != next.BizID {
		t.Fatal("next request did not get its own vote")
	}
}
