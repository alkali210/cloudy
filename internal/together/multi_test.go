package together

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nya-owo/cloudy/internal/music"
)

type fakeMultiAPI struct {
	state   music.MultiRoomState
	beat    music.MultiRoomBeat
	opRes   music.MultiSongOpResult
	inv     music.MultiInvitation
	link    string
	beatErr error
	joinErr error
	left    []string
	ops     []music.MultiSongOp
	invited [][]string
}

func (f *fakeMultiAPI) Status(context.Context) (music.MultiRoomState, error) { return f.state, nil }
func (f *fakeMultiAPI) Create(context.Context, string, []string, int64, []string) (music.MultiRoomState, error) {
	return f.state, nil
}
func (f *fakeMultiAPI) Parse(context.Context, string) (music.MultiInvitation, error) {
	return f.inv, nil
}
func (f *fakeMultiAPI) Link(_ context.Context, room, inviter string) (string, error) {
	if f.link != "" {
		return f.link, nil
	}
	return "https://st.music.163.com/listen-together/multishare/?roomId=" + room + "&inviterUid=" + inviter + "&isFLT=false", nil
}
func (f *fakeMultiAPI) Join(context.Context, string, string) (music.MultiRoomState, error) {
	if f.joinErr != nil {
		return music.MultiRoomState{}, f.joinErr
	}
	return f.state, nil
}
func (f *fakeMultiAPI) Invite(_ context.Context, _ string, users []string) error {
	f.invited = append(f.invited, users)
	return nil
}
func (f *fakeMultiAPI) Heartbeat(context.Context, string) (music.MultiRoomBeat, error) {
	if f.beatErr != nil {
		return music.MultiRoomBeat{}, f.beatErr
	}
	return f.beat, nil
}
func (f *fakeMultiAPI) Operate(_ context.Context, _ string, op music.MultiSongOp) (music.MultiSongOpResult, error) {
	f.ops = append(f.ops, op)
	return f.opRes, nil
}
func (f *fakeMultiAPI) Leave(_ context.Context, room string) error {
	f.left = append(f.left, room)
	return nil
}

type multiChatWriter struct {
	*fakeMultiAPI
	writes chan [4]string
	finish chan struct{}
}

func (s *multiChatWriter) MsgSend(ctx context.Context, room, chatID, text, viewer string) error {
	s.writes <- [4]string{room, chatID, text, viewer}
	select {
	case <-s.finish:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// A slow chat write can't stall playback, move to a replacement chat, or report success after leaving.
func TestMultiSessionChatSend(t *testing.T) {
	api := &multiChatWriter{
		fakeMultiAPI: &fakeMultiAPI{
			state: music.MultiRoomState{Room: &music.MultiRoom{ID: "r", ChatID: "12"}},
			beat:  music.MultiRoomBeat{ChatID: "34"},
		},
		writes: make(chan [4]string, 2), finish: make(chan struct{}),
	}
	s := NewMulti(api, "me", time.Now)
	if r, _, ok, err := s.Restore(); !ok || err != nil || r.ChatID != "12" {
		t.Fatal(r, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancel()
	if !errors.Is(s.MsgSend(ctx, "r", "12", "cancelled"), context.Canceled) {
		t.Fatal("sent a cancelled write")
	}
	result := make(chan error, 1)
	go func() { result <- s.MsgSend(t.Context(), "r", "12", "hi") }()
	select {
	case got := <-api.writes:
		if got != [4]string{"r", "12", "hi", "me"} {
			t.Fatalf("wrong address %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("send not started")
	}
	poll := make(chan error, 1)
	go func() { _, err := s.Poll(); poll <- err }()
	select {
	case err := <-poll:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("send blocked the heartbeat")
	}
	s.Forget()
	close(api.finish)
	if !errors.Is(<-result, ErrEnded) {
		t.Fatal("accepted late reply")
	}
	if _, _, ok, err := s.Restore(); !ok || err != nil {
		t.Fatal("restore", err)
	}
	if _, err := s.Poll(); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Room(); r.ChatID != "34" {
		t.Fatal("lost chat address from heartbeat", r)
	}
	if !errors.Is(s.MsgSend(t.Context(), "r", "12", "stale"), ErrEnded) || len(api.writes) != 0 {
		t.Fatal("sent to an outdated chat")
	}
}

// A delayed heart must not follow the same song into a different request or outlive a stopped room.
func TestMultiSessionRedHeart(t *testing.T) {
	cur := music.MultiRoomSong{Song: "300", BizID: "new"}
	api := &fakeMultiAPI{state: music.MultiRoomState{Room: &music.MultiRoom{ID: "r"}, Playback: &music.MultiRoomPlayback{Play: &cur}}}
	s := NewMulti(api, "me", time.Now)
	if _, _, ok, err := s.Restore(); !ok || err != nil {
		t.Fatal("restore", err)
	}
	stop := make(chan struct{})
	s.RedHeart(t.Context(), stop, "r", "300", "old")
	s.RedHeart(t.Context(), stop, "other", "300", "new")
	s.RedHeart(t.Context(), stop, "r", "301", "new")
	close(stop)
	s.RedHeart(t.Context(), stop, "r", "300", "new")
	if len(api.ops) != 0 {
		t.Fatal("stale activities", api.ops)
	}
	api.opRes = music.MultiSongOpResult{OK: false, Playback: &music.MultiRoomPlayback{Play: &music.MultiRoomSong{Song: "301", BizID: "other"}}}
	s.RedHeart(t.Context(), nil, "r", "300", "new")
	if song, _, _ := s.Position(); song != "300" || len(api.ops) != 1 || api.ops[0].Type != music.MultiOpRedHeart {
		t.Fatal("activity changed playback or was lost", song, api.ops)
	}
}

// A new ownership or system flag must reach the UI even if neither song nor request ID changed.
func TestMultiSessionRequestOwnerChanged(t *testing.T) {
	cur := music.MultiRoomSong{Song: "1", BizID: "now"}
	entry := music.MultiRoomSong{Song: "2", BizID: "request", RcmdUID: "me"}
	api := &fakeMultiAPI{state: music.MultiRoomState{
		Room:     &music.MultiRoom{ID: "room"},
		Playback: &music.MultiRoomPlayback{Play: &cur, Next: []music.MultiRoomSong{entry}},
	}}
	s := NewMulti(api, "me", time.Now)
	if _, _, ok, err := s.Restore(); err != nil || !ok {
		t.Fatal("restore", err)
	}
	entry.System = true
	api.beat.Playback = &music.MultiRoomPlayback{Play: &cur, Next: []music.MultiRoomSong{entry}}
	f, err := s.Poll()
	if err != nil || f == nil || !f.ListChanged || len(f.Next) != 1 || !f.Next[0].System {
		t.Fatalf("changed request not delivered: %+v, %v", f, err)
	}
}

// Heartbeats omit inline RcmdName while status responses include it; alternating
// between them must not emit spurious ListChanged updates.
func TestMultiSessionIgnoresRcmdNameFlicker(t *testing.T) {
	cur := music.MultiRoomSong{Song: "1", BizID: "now", RcmdUID: "1", RcmdName: "房主"}
	withName := music.MultiRoomSong{Song: "2", BizID: "b2", RcmdUID: "1", RcmdName: "房主"}
	withoutName := music.MultiRoomSong{Song: "2", BizID: "b2", RcmdUID: "1"}
	api := &fakeMultiAPI{
		state: music.MultiRoomState{
			Room:     &music.MultiRoom{ID: "room"},
			Playback: &music.MultiRoomPlayback{Play: &cur, Next: []music.MultiRoomSong{withName}, PlayedMS: 1000, DurationMS: 180000, Version: 1},
		},
		beat: music.MultiRoomBeat{
			NextMS:   2000,
			Playback: &music.MultiRoomPlayback{Play: &cur, Next: []music.MultiRoomSong{withoutName}, PlayedMS: 1000, DurationMS: 180000, Version: 1},
		},
	}
	s := NewMulti(api, "1", func() time.Time { return time.Unix(1700000000, 0) })
	if _, _, ok, err := s.Restore(); err != nil || !ok {
		t.Fatal("restore", err)
	}
	if f, err := s.Poll(); err != nil || f != nil {
		t.Fatalf("heartbeat omitting RcmdName emitted follow %+v, err=%v", f, err)
	}
	// Refresh honors a cancelled context rather than hanging.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Refresh(ctx); err == nil {
		t.Fatal("Refresh ignored cancelled context")
	}
}

// Creating a multi-person room attaches its playback and tracks queue/song updates on poll.
func TestMultiSessionCreatePollAndEnd(t *testing.T) {
	now := time.Unix(1700000000, 0)
	api := &fakeMultiAPI{}
	s := NewMulti(api, "1", func() time.Time { return now })

	// First Status inside Create returns empty, then Create returns the new room.
	api.state = music.MultiRoomState{
		Room: &music.MultiRoom{
			ID: "mr1", Creator: "1", OnlineCount: 1,
			Users:      []music.User{{ID: "1", Name: "我"}},
			Permission: music.MultiRoomPermission{AddSong: true, SwitchSong: true, TopSong: true},
		},
		Playback: &music.MultiRoomPlayback{
			Play:       &music.MultiRoomSong{Song: "100", BizID: "b100"},
			Next:       []music.MultiRoomSong{{Song: "200", BizID: "b200"}},
			PlayedMS:   1500,
			DurationMS: 180000,
			Version:    1,
		},
	}
	room, f, err := s.Create("100", []string{"200"}, 0, nil)
	if err != nil || room.ID != "mr1" || f == nil || f.Play.Song != "100" || f.Position != 1500*time.Millisecond {
		t.Fatalf("create: room=%+v follow=%+v err=%v", room, f, err)
	}

	// Unchanged heartbeat within drift limit emits nothing.
	now = now.Add(2 * time.Second)
	api.beat = music.MultiRoomBeat{
		NextMS: 30000,
		Playback: &music.MultiRoomPlayback{
			Play:       &music.MultiRoomSong{Song: "100", BizID: "b100"},
			Next:       []music.MultiRoomSong{{Song: "200", BizID: "b200"}},
			PlayedMS:   3600, // 1500 + 2000 = 3500, within drift limit
			DurationMS: 180000,
			Version:    1,
		},
	}
	if pf, err := s.Poll(); err != nil || pf != nil {
		t.Fatalf("steady poll: follow=%+v err=%v", pf, err)
	}

	// Next song arrives via heartbeat: SongChanged must be true.
	now = now.Add(2 * time.Second)
	api.beat.Playback = &music.MultiRoomPlayback{
		Play:       &music.MultiRoomSong{Song: "200", BizID: "b200"},
		Next:       []music.MultiRoomSong{{Song: "300", BizID: "b300"}},
		PlayedMS:   500,
		DurationMS: 200000,
		Version:    2,
	}
	pf, err := s.Poll()
	if err != nil || pf == nil || !pf.SongChanged || pf.Play.Song != "200" || len(pf.Next) != 1 {
		t.Fatalf("song switch poll: follow=%+v err=%v", pf, err)
	}

	// Older snapshot version is ignored.
	api.beat.Playback = &music.MultiRoomPlayback{
		Play:     &music.MultiRoomSong{Song: "100", BizID: "b100"},
		PlayedMS: 5000,
		Version:  1,
	}
	if pf, err := s.Poll(); err != nil || pf != nil {
		t.Fatalf("stale version should be ignored: follow=%+v err=%v", pf, err)
	}

	// Room ending returns ErrEnded and clears the session.
	api.beatErr = music.ErrRoomEnded
	if _, err := s.Poll(); !errors.Is(err, ErrEnded) {
		t.Fatalf("expected ErrEnded, got %v", err)
	}
	if _, ok := s.Room(); ok {
		t.Fatal("session should be empty after ErrEnded")
	}
}

// Joining a follow-listen link is rejected with ErrFollowRoom without mutating the session.
func TestMultiSessionRejectsFollowLink(t *testing.T) {
	api := &fakeMultiAPI{inv: music.MultiInvitation{Room: "flt1", Inviter: "2", Follow: true}}
	s := NewMulti(api, "1", time.Now)
	if _, _, err := s.Join("https://st.music.163.com/listen-together/multishare/?roomId=flt1&isFLT=true"); !errors.Is(err, music.ErrFollowRoom) {
		t.Fatalf("got %v, want ErrFollowRoom", err)
	}
	if _, ok := s.Room(); ok {
		t.Fatal("should not be in a room")
	}
}

// Operate applies the server's returned snapshot immediately and updates add-song cooldown.
func TestMultiSessionOperateImmediateFollow(t *testing.T) {
	now := time.Unix(1700000000, 0)
	api := &fakeMultiAPI{
		state: music.MultiRoomState{
			Room: &music.MultiRoom{ID: "mr1", Creator: "1", OnlineCount: 2},
			Playback: &music.MultiRoomPlayback{
				Play:    &music.MultiRoomSong{Song: "100", BizID: "b100"},
				Version: 1,
			},
		},
		opRes: music.MultiSongOpResult{
			OK:        true,
			Message:   "点歌成功",
			BizID:     "b300",
			NextAddMS: 15000,
			Playback: &music.MultiRoomPlayback{
				Play:    &music.MultiRoomSong{Song: "100", BizID: "b100"},
				Next:    []music.MultiRoomSong{{Song: "300", BizID: "b300"}},
				Version: 2,
			},
		},
	}
	s := NewMulti(api, "1", func() time.Time { return now })
	if _, _, _, err := s.Restore(); err != nil {
		t.Fatal(err)
	}
	f, msg, err := s.Operate(context.Background(), music.MultiSongOp{Type: music.MultiOpAdd, Song: "300"})
	if err != nil || msg != "点歌成功" || f == nil || !f.ListChanged || len(f.Next) != 1 || f.Next[0].Song != "300" {
		t.Fatalf("operate: follow=%+v msg=%q err=%v", f, msg, err)
	}
	r, ok := s.Room()
	if !ok || !r.NextAddAt.Equal(now.Add(15*time.Second)) {
		t.Fatalf("cooldown not updated: %+v", r)
	}
}

type multiQueueAPI struct {
	*fakeMultiAPI
	waitList []music.MultiRoomSong
	waitErr  error
	calls    int
}

func (q *multiQueueAPI) WaitList(context.Context, string) ([]music.MultiRoomSong, error) {
	q.calls++
	if q.waitErr != nil {
		return nil, q.waitErr
	}
	return q.waitList, nil
}

// When status/heartbeat only returns a 4-song preview, MultiSession fetches the
// full waiting queue via MultiQueue, keeps it across unchanged heartbeats, and
// refreshes it when waitCount grows beyond the preview.
func TestMultiSessionFullWaitList(t *testing.T) {
	now := time.Unix(1700000000, 0)
	preview := []music.MultiRoomSong{
		{Song: "2", BizID: "b2", RcmdUID: "10"},
		{Song: "3", BizID: "b3", RcmdUID: "11"},
		{Song: "4", BizID: "b4", RcmdUID: "12"},
		{Song: "5", BizID: "b5", System: true},
	}
	full := []music.MultiRoomSong{
		{Song: "1", BizID: "b1", RcmdUID: "10", RcmdName: "房主"}, // currently playing: excluded by BizID
		{Song: "2", BizID: "b2", RcmdUID: "10", RcmdName: "房主"},
		{Song: "3", BizID: "b3", RcmdUID: "11", RcmdName: "朋友A"},
		{Song: "4", BizID: "b4", RcmdUID: "12", RcmdName: "朋友B"},
		{Song: "5", BizID: "b5"},
		{Song: "6", BizID: "b6", RcmdUID: "13", RcmdName: "朋友C"},
		{Song: "7", BizID: "b7", RcmdUID: "14", RcmdName: "朋友D"},
	}
	api := &multiQueueAPI{
		fakeMultiAPI: &fakeMultiAPI{
			state: music.MultiRoomState{
				Room: &music.MultiRoom{ID: "mr1", Creator: "10", OnlineCount: 3},
				Playback: &music.MultiRoomPlayback{
					Play:       &music.MultiRoomSong{Song: "1", BizID: "b1", RcmdUID: "10"},
					Next:       preview,
					PlayedMS:   10000,
					DurationMS: 200000,
					Version:    5,
					WaitCount:  6,
				},
			},
			beat: music.MultiRoomBeat{
				NextMS: 2000,
				Playback: &music.MultiRoomPlayback{
					Play:       &music.MultiRoomSong{Song: "1", BizID: "b1", RcmdUID: "10"},
					Next:       preview,
					PlayedMS:   12000,
					DurationMS: 200000,
					Version:    5,
					WaitCount:  6,
				},
			},
		},
		waitList: full,
	}
	s := NewMulti(api, "10", func() time.Time { return now })
	_, f, ok, err := s.Restore()
	if err != nil || !ok || f == nil {
		t.Fatalf("restore: ok=%v follow=%+v err=%v", ok, f, err)
	}
	if api.calls != 1 {
		t.Fatalf("expected 1 WaitList call on restore, got %d", api.calls)
	}
	if len(f.Next) != 6 || f.Next[0].Song != "2" || f.Next[5].Song != "7" || f.Next[5].RcmdName != "朋友D" || !f.Next[3].System {
		t.Fatalf("unexpected full queue: %+v", f.Next)
	}

	// Unchanged heartbeat must NOT truncate back to the 4-song preview or refetch WaitList.
	now = now.Add(2 * time.Second)
	if bf, err := s.Poll(); err != nil || bf != nil {
		t.Fatalf("unchanged heartbeat should emit nothing, got follow=%+v err=%v", bf, err)
	}
	if api.calls != 1 {
		t.Fatalf("unchanged heartbeat should not refetch WaitList, calls=%d", api.calls)
	}

	// When a new song is requested beyond slot 4, waitCount rises while preview stays identical.
	now = now.Add(2 * time.Second)
	api.beat.Playback.PlayedMS = 14000
	api.beat.Playback.WaitCount = 7
	api.waitList = append(append([]music.MultiRoomSong{}, full...), music.MultiRoomSong{
		Song: "8", BizID: "b8", RcmdUID: "15", RcmdName: "朋友E",
	})
	bf, err := s.Poll()
	if err != nil || bf == nil || !bf.ListChanged || len(bf.Next) != 7 || bf.Next[6].Song != "8" {
		t.Fatalf("expected updated 7-song queue, got follow=%+v err=%v", bf, err)
	}
	if api.calls != 2 {
		t.Fatalf("expected 2 WaitList calls, got %d", api.calls)
	}
}

// If the source plugin does not implement WaitList (ErrUnsupported), MultiSession
// stops calling it and falls back cleanly to the preview list.
func TestMultiSessionWaitListUnsupportedFallback(t *testing.T) {
	now := time.Unix(1700000000, 0)
	preview := []music.MultiRoomSong{
		{Song: "2", BizID: "b2"},
		{Song: "3", BizID: "b3"},
		{Song: "4", BizID: "b4"},
		{Song: "5", BizID: "b5"},
	}
	api := &multiQueueAPI{
		fakeMultiAPI: &fakeMultiAPI{
			state: music.MultiRoomState{
				Room: &music.MultiRoom{ID: "mr1", Creator: "10"},
				Playback: &music.MultiRoomPlayback{
					Play:      &music.MultiRoomSong{Song: "1", BizID: "b1"},
					Next:      preview,
					Version:   1,
					WaitCount: 8,
				},
			},
			beat: music.MultiRoomBeat{
				NextMS: 2000,
				Playback: &music.MultiRoomPlayback{
					Play:      &music.MultiRoomSong{Song: "1", BizID: "b1"},
					Next:      preview,
					Version:   2,
					WaitCount: 9,
				},
			},
		},
		waitErr: music.ErrUnsupported,
	}
	s := NewMulti(api, "10", func() time.Time { return now })
	_, f, ok, err := s.Restore()
	if err != nil || !ok || f == nil || len(f.Next) != 4 {
		t.Fatalf("restore fallback: ok=%v follow=%+v err=%v", ok, f, err)
	}
	now = now.Add(2 * time.Second)
	if _, err := s.Poll(); err != nil {
		t.Fatal(err)
	}
	if api.calls != 1 {
		t.Fatalf("expected unsupported WaitList to be called once, got %d", api.calls)
	}
}

// A vote does not force a seek on a partial echo. Only an authoritative
// change of request advances the room, including a repeat of the same song.
func TestMultiSessionSkipVote(t *testing.T) {
	now := time.Now()
	cur := music.MultiRoomSong{Song: "300", BizID: "first"}
	api := &fakeMultiAPI{state: music.MultiRoomState{
		Room:     &music.MultiRoom{ID: "room", Creator: "owner"},
		Playback: &music.MultiRoomPlayback{Play: &cur, PlayedMS: 24000, DurationMS: 180000, Version: 2},
	}}
	s := NewMulti(api, "guest", func() time.Time { return now })
	if _, _, ok, err := s.Restore(); !ok || err != nil {
		t.Fatalf("restore: %v", err)
	}
	op := music.MultiSongOp{Type: music.MultiOpSwitch, Song: cur.Song, BizID: cur.BizID, Vote: true}
	api.opRes = music.MultiSongOpResult{OK: true, Playback: &music.MultiRoomPlayback{Play: &cur}}
	if f, _, err := s.Operate(t.Context(), op); f != nil || err != nil {
		t.Fatalf("echo: %+v %v", f, err)
	}
	if _, p, _ := s.Position(); p != 24*time.Second {
		t.Fatalf("vote reset clock: %v", p)
	}
	next := music.MultiRoomSong{Song: "300", BizID: "repeat"}
	api.opRes.Playback = &music.MultiRoomPlayback{Play: &next, Version: 3}
	f, _, err := s.Operate(t.Context(), op)
	if err != nil || f == nil || !f.SongChanged || f.Play.BizID != "repeat" {
		t.Fatalf("switch: %+v %v", f, err)
	}
	if _, _, err := s.Operate(t.Context(), op); !errors.Is(err, music.ErrRefused) || len(api.ops) != 2 {
		t.Fatalf("stale vote reached the room: %v %+v", err, api.ops)
	}
}
