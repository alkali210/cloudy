package together

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nya-owo/cloudy/internal/music"
)

const (
	multiPollEvery   = 2 * time.Second
	multiStatusEvery = 6 * time.Second
	multiDriftLimit  = 3 * time.Second
	// The room says how often to beat. We keep to its pace, within what
	// the player can stay in step with: the beat is what says what plays,
	// and a song that changes must be noticed.
	multiBeatMin = 2 * time.Second
	multiBeatMax = 10 * time.Second
)

// MultiFollow is what a multi-person room asks of the player here. Unlike a
// two-person room, playback runs on the room's clock continuously: there is no
// shared pause or scrub.
type MultiFollow struct {
	Play        music.MultiRoomSong
	Next        []music.MultiRoomSong
	Position    time.Duration
	Duration    time.Duration
	Version     int64
	ForceSync   bool
	SongChanged bool
	ListChanged bool
}

// MultiRoom is the multi-person room the listener is currently in.
type MultiRoom struct {
	ID            string
	ChatID        string
	Creator       string
	Type          string
	OnlineCount   int
	Members       []music.User
	Requesters    []music.User
	StatusText    string
	Permission    music.MultiRoomPermission
	OnlineSeconds int64
	NextAddAt     time.Time
}

// CanVoteSkip keeps the regular room's vote separate from a host's
// immediate switch and from special room management operations.
func (r MultiRoom) CanVoteSkip(me, biz string) bool {
	biz = strings.TrimSpace(biz)
	return r.ID != "" && me != "" && biz != "" && biz != "0" && biz != "-1" &&
		!r.Permission.SpecialOperate && !(me == r.Creator && r.Permission.SwitchSong)
}

// MultiSession keeps a player in step with a multi-person listening room of a
// source's MultiTogether group. Its methods are safe for concurrent use.
//
// Serialize playback updates separately from state reads. Leave and Forget
// invalidate in-flight updates without waiting for a network round trip.
type MultiSession struct {
	api music.MultiTogether
	me  string
	now func() time.Time

	// Acquire op before mu, never while holding mu.
	op sync.Mutex

	// mu guards the fields below.
	mu                  sync.Mutex
	room                MultiRoom
	version             int64
	playSong            string
	playBizID           string
	next                []music.MultiRoomSong
	preview             []music.MultiRoomSong
	waitCount           int64
	haveFullQueue       bool
	waitListUnsupported bool
	playPos             time.Duration
	playDur             time.Duration
	playAt              time.Time
	nextStatus          time.Time
	// beatEvery is the interval requested by the last successful heartbeat.
	beatEvery time.Duration
	failures  int
	// gen rises when the room is dropped, so that an answer on its way
	// back is dropped with it.
	gen int64
}

// NewMulti starts a multi-person room session for the account me.
func NewMulti(api music.MultiTogether, me string, now func() time.Time) *MultiSession {
	return &MultiSession{api: api, me: me, now: now}
}

// Room returns the current multi-person room, and whether the session is in one.
func (s *MultiSession) Room() (MultiRoom, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.cloneRoomLocked()
	return r, r.ID != ""
}

// Position estimates where the room's current song is at now.
func (s *MultiSession) Position() (song string, pos, dur time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.room.ID == "" || s.playSong == "" {
		return "", 0, 0
	}
	p := s.playPos
	if !s.playAt.IsZero() {
		if dt := s.now().Sub(s.playAt); dt > 0 {
			p += dt
		}
	}
	if s.playDur > 0 && p > s.playDur {
		p = s.playDur
	}
	return s.playSong, p, s.playDur
}

// Delay follows the server's heartbeat interval, backing off on failures.
func (s *MultiSession) Delay() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := max(multiPollEvery, s.beatEvery)
	for i := 0; i < s.failures && d < maxDelay; i++ {
		d *= 2
	}
	return min(d, maxDelay)
}

// Restore finds a multi-person room the account is already in.
func (s *MultiSession) Restore() (MultiRoom, *MultiFollow, bool, error) {
	gen := s.genOf()
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.checkGen(gen); err != nil {
		return MultiRoom{}, nil, false, err
	}
	sent := s.now()
	st, err := s.api.Status(context.Background())
	if err != nil || st.Room == nil || st.Room.ID == "" || st.Room.Closed {
		return MultiRoom{}, nil, false, err
	}
	got := s.now()
	room, f, err := s.takeRoom(context.Background(), gen, st, got, halfRTT(sent, got))
	if err != nil {
		return MultiRoom{}, nil, false, err
	}
	return room, f, true, nil
}

// Create opens a multi-person room starting at song, or takes up one the
// account is already in.
func (s *MultiSession) Create(song string, nextSongs []string, played time.Duration, invite []string) (MultiRoom, *MultiFollow, error) {
	gen := s.genOf()
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.checkGen(gen); err != nil {
		return MultiRoom{}, nil, err
	}
	if r, ok := s.Room(); ok {
		return r, nil, ErrInRoom
	}
	sent := s.now()
	st, err := s.api.Status(context.Background())
	if err != nil {
		return MultiRoom{}, nil, err
	}
	if st.Room != nil && st.Room.ID != "" && !st.Room.Closed {
		got := s.now()
		return s.takeRoom(context.Background(), gen, st, got, halfRTT(sent, got))
	}
	if err := s.checkGen(gen); err != nil {
		return MultiRoom{}, nil, err
	}
	sent = s.now()
	st, err = s.api.Create(context.Background(), song, nextSongs, max(played.Milliseconds(), 0), invite)
	if err != nil {
		return MultiRoom{}, nil, err
	}
	if st.Room == nil || st.Room.ID == "" {
		return MultiRoom{}, nil, errors.New("together: empty multi room")
	}
	got := s.now()
	return s.takeRoom(context.Background(), gen, st, got, halfRTT(sent, got))
}

// Join joins the multi-person room named by link.
func (s *MultiSession) Join(link string) (MultiRoom, *MultiFollow, error) {
	gen := s.genOf()
	inv, err := s.api.Parse(context.Background(), link)
	if err != nil {
		return MultiRoom{}, nil, err
	}
	if inv.Follow {
		return MultiRoom{}, nil, music.ErrFollowRoom
	}
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.checkGen(gen); err != nil {
		return MultiRoom{}, nil, err
	}
	if r, ok := s.Room(); ok {
		return r, nil, ErrInRoom
	}
	sent := s.now()
	st, err := s.api.Status(context.Background())
	if err != nil {
		return MultiRoom{}, nil, err
	}
	if st.Room != nil && st.Room.ID != "" && !st.Room.Closed {
		if st.Room.ID != inv.Room {
			return MultiRoom{}, nil, ErrInRoom
		}
		got := s.now()
		return s.takeRoom(context.Background(), gen, st, got, halfRTT(sent, got))
	}
	if err := s.checkGen(gen); err != nil {
		return MultiRoom{}, nil, err
	}
	sent = s.now()
	st, err = s.api.Join(context.Background(), inv.Room, inv.Inviter)
	if err != nil {
		return MultiRoom{}, nil, err
	}
	if st.Room == nil || st.Room.ID == "" {
		return MultiRoom{}, nil, errors.New("together: empty multi room")
	}
	got := s.now()
	return s.takeRoom(context.Background(), gen, st, got, halfRTT(sent, got))
}

// Invite invites users into the current multi-person room.
func (s *MultiSession) Invite(ctx context.Context, users []string) error {
	s.mu.Lock()
	id := s.room.ID
	s.mu.Unlock()
	if id == "" || len(users) == 0 {
		return nil
	}
	return s.api.Invite(ctx, id, users)
}

// Link returns the shareable invitation link for the current multi-person room.
func (s *MultiSession) Link(ctx context.Context) (string, error) {
	s.mu.Lock()
	id := s.room.ID
	s.mu.Unlock()
	if id == "" {
		return "", ErrEnded
	}
	return s.api.Link(ctx, id, s.me)
}

// MsgHistory is read-only and independent of the playback operation lock.
// The viewer comes from the signed-in session, never from a message or UI input.
func (s *MultiSession) MsgHistory(ctx context.Context, room, cursor string) (music.MultiChatPage, error) {
	chat, ok := s.api.(music.MultiChat)
	if !ok || s.me == "" {
		return music.MultiChatPage{}, music.ErrUnsupported
	}
	s.mu.Lock()
	gen, current := s.gen, s.room.ID
	s.mu.Unlock()
	if room == "" || room != current {
		return music.MultiChatPage{}, ErrEnded
	}
	page, err := chat.MsgHistory(ctx, room, cursor, s.me)
	if s.checkGen(gen) != nil {
		return music.MultiChatPage{}, ErrEnded
	}
	return page, err
}

// MsgSend uses the address the listener saw when composing the message.
// Never retarget a pending write if a heartbeat has changed the chatroom.
// A message can wait for the service independently of the playback loop.
func (s *MultiSession) MsgSend(ctx context.Context, room, chatID, text string) error {
	chat, ok := s.api.(music.MultiChatSender)
	if !ok || s.me == "" || chatID == "" {
		return music.ErrUnsupported
	}
	s.mu.Lock()
	gen, current := s.gen, room != "" && s.room.ID == room && s.room.ChatID == chatID
	s.mu.Unlock()
	if !current {
		return ErrEnded
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := chat.MsgSend(ctx, room, chatID, text, s.me)
	if s.checkGen(gen) != nil {
		return ErrEnded
	}
	return err
}

// RedHeart is a best-effort activity, not a playback command. Recheck the
// entry after any heartbeat or switch ahead of us. Neither a refusal nor a
// late snapshot should change playback, polling backoff or the personal save.
func (s *MultiSession) RedHeart(ctx context.Context, stop <-chan struct{}, room, song, biz string) bool {
	s.op.Lock()
	defer s.op.Unlock()
	s.mu.Lock()
	current := room != "" && room == s.room.ID && song == s.playSong && biz != "" && biz == s.playBizID
	s.mu.Unlock()
	if !current || ctx.Err() != nil {
		return false
	}
	select {
	case <-stop:
		return false
	default:
	}
	res, err := s.api.Operate(ctx, room, music.MultiSongOp{Type: music.MultiOpRedHeart, Song: song, BizID: biz})
	return err == nil && res.OK
}

// Operate performs a song operation in the current room.
// Any updated playback snapshot returned by the server is applied immediately.
func (s *MultiSession) Operate(ctx context.Context, op music.MultiSongOp) (*MultiFollow, string, error) {
	gen := s.genOf()
	s.op.Lock()
	defer s.op.Unlock()
	s.mu.Lock()
	id, stale := s.room.ID, s.gen != gen
	// A heartbeat can have advanced the room while the vote waited for
	// s.op, even to another request for the same song.
	validVote := !op.Vote || (op.Type == music.MultiOpSwitch && s.room.CanVoteSkip(s.me, op.BizID) &&
		op.Song != "" && op.Song == s.playSong && op.BizID == s.playBizID)
	s.mu.Unlock()
	if id == "" || stale {
		return nil, "", ErrEnded
	}
	if !validVote {
		return nil, "", music.Fail(music.ErrRefused, "房间状态已更新，请重新选择歌曲")
	}
	sent := s.now()
	res, err := s.api.Operate(ctx, id, op)
	if err != nil {
		return nil, "", s.noteFailure(gen, err)
	}
	got := s.now()
	s.mu.Lock()
	if s.gen != gen {
		s.mu.Unlock()
		return nil, "", ErrEnded
	}
	if res.NextAddMS > 0 {
		s.room.NextAddAt = got.Add(time.Duration(res.NextAddMS) * time.Millisecond)
	} else if op.Type == music.MultiOpAdd && res.OK {
		s.room.NextAddAt = time.Time{}
	}
	s.mu.Unlock()
	var f *MultiFollow
	// A vote can echo just the current request without the room clock.
	// Do not seek, reset the queue or unpause on that acknowledgement.
	if op.Vote && res.Playback != nil {
		play := res.Playback.Play
		if play == nil || (play.Song == op.Song && (play.BizID == "" || play.BizID == op.BizID)) {
			res.Playback = nil
		}
	}
	if res.Playback != nil {
		refreshFull := res.OK && (op.Type == music.MultiOpAdd || op.Type == music.MultiOpTop || op.Type == music.MultiOpRemove || op.Type == music.MultiOpSwitch)
		var applyErr error
		f, applyErr = s.applyPlayback(ctx, gen, id, res.Playback, got, halfRTT(sent, got), op.Type == music.MultiOpSwitch, refreshFull)
		if applyErr != nil {
			return nil, "", applyErr
		}
	}
	if !res.OK {
		msg := res.Message
		if msg == "" {
			msg = "操作未能完成"
		}
		return f, msg, music.Fail(music.ErrRefused, msg)
	}
	return f, res.Message, nil
}

// Poll refreshes playback state via heartbeat and periodically refreshes room
// members and permissions via Status. ErrEnded means the room is gone.
func (s *MultiSession) Poll() (*MultiFollow, error) {
	return s.poll(context.Background(), false)
}

// Refresh is Poll bounded by ctx, used for on-demand refreshes after an
// operation whose response omits the updated queue.
func (s *MultiSession) Refresh(ctx context.Context) (*MultiFollow, error) {
	return s.poll(ctx, true)
}

func (s *MultiSession) poll(ctx context.Context, refreshFull bool) (*MultiFollow, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	gen := s.genOf()
	s.op.Lock()
	defer s.op.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	id, stale := s.room.ID, s.gen != gen
	wantStatus := !s.now().Before(s.nextStatus)
	s.mu.Unlock()
	if id == "" || stale {
		return nil, nil
	}

	var f *MultiFollow
	if wantStatus {
		sent := s.now()
		st, err := s.api.Status(ctx)
		if err != nil {
			return nil, s.noteFailure(gen, err)
		}
		got := s.now()
		s.mu.Lock()
		if s.gen != gen {
			s.mu.Unlock()
			return nil, ErrEnded
		}
		if st.Room == nil || st.Room.ID != id || st.Room.Closed {
			s.resetLocked()
			s.mu.Unlock()
			return nil, ErrEnded
		}
		s.attachLocked(st, got)
		s.nextStatus = got.Add(multiStatusEvery)
		s.mu.Unlock()
		if st.Playback != nil {
			sf, applyErr := s.applyPlayback(ctx, gen, id, st.Playback, got, halfRTT(sent, got), false, true)
			if applyErr != nil {
				return nil, applyErr
			}
			f = sf
		}
	}
	sent := s.now()
	beat, err := s.api.Heartbeat(ctx, id)
	if err != nil {
		// Status may have already advanced the session; don't lose its update.
		err = s.noteFailure(gen, err)
		if errors.Is(err, ErrEnded) {
			return nil, err
		}
		return f, err
	}
	got := s.now()
	s.mu.Lock()
	if s.gen != gen {
		s.mu.Unlock()
		return nil, ErrEnded
	}
	if beat.Closed {
		s.resetLocked()
		s.mu.Unlock()
		return nil, ErrEnded
	}
	if beat.ChatID != "" {
		s.room.ChatID = beat.ChatID
	}
	if beat.OnlineSeconds > s.room.OnlineSeconds {
		s.room.OnlineSeconds = beat.OnlineSeconds
	}
	if beat.NextAddMS > 0 {
		s.room.NextAddAt = got.Add(time.Duration(beat.NextAddMS) * time.Millisecond)
	} else {
		s.room.NextAddAt = time.Time{}
	}
	s.mu.Unlock()
	if beat.Playback != nil {
		bf, applyErr := s.applyPlayback(ctx, gen, id, beat.Playback, got, halfRTT(sent, got), false, refreshFull && !wantStatus)
		if applyErr != nil {
			return nil, applyErr
		}
		if bf != nil {
			f = bf
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen {
		return nil, ErrEnded
	}
	s.beatEvery = time.Duration(min(max(beat.NextMS, multiBeatMin.Milliseconds()), multiBeatMax.Milliseconds())) * time.Millisecond
	s.failures = 0
	return f, nil
}

// Leave exits the current multi-person room and returns the server's tracked
// listening duration.
func (s *MultiSession) Leave(ctx context.Context) (time.Duration, error) {
	s.mu.Lock()
	id := s.room.ID
	dur := time.Duration(s.room.OnlineSeconds) * time.Second
	// The room is gone here, whatever the server answers: a call that is
	// on its way must not bring it back.
	s.resetLocked()
	s.mu.Unlock()
	if id == "" {
		return 0, nil
	}
	return dur, s.api.Leave(ctx, id)
}

// Forget drops the room locally without calling the server.
func (s *MultiSession) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetLocked()
}

// genOf is the room's generation, for a call that is on its way to the
// server to check against when it comes back.
func (s *MultiSession) genOf() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// checkGen reports ErrEnded when the room has been dropped since gen was
// taken: a call that is on its way must not go on.
func (s *MultiSession) checkGen(gen int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen {
		return ErrEnded
	}
	return nil
}

// takeRoom takes the room state the server sent as ours, when the session is
// still in the room it asked about.
func (s *MultiSession) takeRoom(ctx context.Context, gen int64, st music.MultiRoomState, got time.Time, rttHalf time.Duration) (MultiRoom, *MultiFollow, error) {
	s.mu.Lock()
	if s.gen != gen {
		s.mu.Unlock()
		return MultiRoom{}, nil, ErrEnded
	}
	s.attachLocked(st, got)
	roomID := s.room.ID
	s.mu.Unlock()
	f, err := s.applyPlayback(ctx, gen, roomID, st.Playback, got, rttHalf, true, true)
	if err != nil {
		return MultiRoom{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen {
		return MultiRoom{}, nil, ErrEnded
	}
	return s.cloneRoomLocked(), f, nil
}

// attachLocked takes the room state the server sent as ours.
func (s *MultiSession) attachLocked(st music.MultiRoomState, now time.Time) {
	r := st.Room
	if r == nil {
		return
	}
	if r.ID != s.room.ID {
		s.clearLocked()
		s.room.ID = r.ID
		s.nextStatus = now.Add(multiStatusEvery)
	}
	s.room.ChatID = r.ChatID
	s.room.Creator = r.Creator
	s.room.Type = r.Type
	s.room.OnlineCount = max(r.OnlineCount, len(r.Users))
	if r.Users != nil {
		s.room.Members = slices.Clone(r.Users)
	}
	if r.Requesters != nil {
		s.room.Requesters = slices.Clone(r.Requesters)
	} else {
		s.room.Requesters = nil
	}
	s.room.StatusText = r.StatusText
	s.room.Permission = r.Permission
	if st.OnlineSeconds > s.room.OnlineSeconds {
		s.room.OnlineSeconds = st.OnlineSeconds
	}
	if st.NextAddMS > 0 {
		s.room.NextAddAt = now.Add(time.Duration(st.NextAddMS) * time.Millisecond)
	} else {
		s.room.NextAddAt = time.Time{}
	}
}

func needsFullQueue(p *music.MultiRoomPlayback) bool {
	return p != nil && (p.WaitCount > int64(len(p.Next)) || len(p.Next) >= 4)
}

func (s *MultiSession) fetchWaitList(ctx context.Context, gen int64, roomID string) ([]music.MultiRoomSong, bool) {
	q, ok := s.api.(music.MultiQueue)
	if !ok || roomID == "" {
		return nil, false
	}
	s.mu.Lock()
	unsupported := s.waitListUnsupported || s.gen != gen
	s.mu.Unlock()
	if unsupported {
		return nil, false
	}
	songs, err := q.WaitList(ctx, roomID)
	if err != nil {
		if errors.Is(err, music.ErrUnsupported) {
			s.mu.Lock()
			s.waitListUnsupported = true
			s.mu.Unlock()
		}
		return nil, false
	}
	if s.checkGen(gen) != nil {
		return nil, false
	}
	return songs, true
}

func mergeWaitList(play music.MultiRoomSong, preview, full []music.MultiRoomSong) []music.MultiRoomSong {
	byBiz := make(map[string]music.MultiRoomSong, len(preview))
	for _, p := range preview {
		if p.BizID != "" {
			byBiz[p.BizID] = p
		}
	}
	out := make([]music.MultiRoomSong, 0, len(full))
	for i, item := range full {
		if item.Song == "" {
			continue
		}
		if play.BizID != "" && item.BizID == play.BizID {
			continue
		}
		if play.BizID == "" && i == 0 && item.Song == play.Song && (len(preview) == 0 || preview[0].Song != play.Song) {
			continue
		}
		if item.BizID != "" {
			if p, ok := byBiz[item.BizID]; ok {
				if p.System {
					item.System = true
					item.RcmdUID, item.RcmdName = "", ""
				} else {
					if item.RcmdUID == "" {
						item.RcmdUID = p.RcmdUID
					}
					if item.RcmdName == "" && item.RcmdUID == p.RcmdUID {
						item.RcmdName = p.RcmdName
					}
				}
			}
		}
		out = append(out, item)
	}
	return out
}

func (s *MultiSession) applyPlayback(ctx context.Context, gen int64, roomID string, p *music.MultiRoomPlayback, got time.Time, rttHalf time.Duration, force, refreshFull bool) (*MultiFollow, error) {
	if p == nil || p.Play == nil || p.Play.Song == "" {
		return nil, nil
	}
	s.mu.Lock()
	if s.gen != gen {
		s.mu.Unlock()
		return nil, ErrEnded
	}
	// A forced alignment must not roll back an already newer room clock.
	if p.Version > 0 && p.Version < s.version {
		s.mu.Unlock()
		return nil, nil
	}
	needFull := needsFullQueue(p)
	songChanged := p.Play.Song != s.playSong || (p.Play.BizID != "" && p.Play.BizID != s.playBizID)
	previewChanged := !sameMultiQueue(p.Next, s.preview)
	waitChanged := p.WaitCount != s.waitCount
	versionChanged := p.Version > 0 && p.Version != s.version
	shouldFetch := needFull && !s.waitListUnsupported && (force || refreshFull || !s.haveFullQueue || songChanged || previewChanged || waitChanged || versionChanged)
	s.mu.Unlock()

	var full []music.MultiRoomSong
	var fullOK bool
	if shouldFetch {
		full, fullOK = s.fetchWaitList(ctx, gen, roomID)
		if fullOK {
			full = mergeWaitList(*p.Play, p.Next, full)
			// Guard against an empty race response wiping out a non-empty preview.
			if len(full) == 0 && len(p.Next) > 0 && p.WaitCount > 0 {
				fullOK = false
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen {
		return nil, ErrEnded
	}
	if p.Version > 0 && p.Version < s.version {
		return nil, nil
	}
	pos := time.Duration(max(p.PlayedMS, 0))*time.Millisecond + rttHalf
	dur := time.Duration(max(p.DurationMS, 0)) * time.Millisecond
	if dur > 0 && pos > dur {
		pos = dur
	}
	songChanged = p.Play.Song != s.playSong || (p.Play.BizID != "" && p.Play.BizID != s.playBizID)
	previewChanged = !sameMultiQueue(p.Next, s.preview)

	var next []music.MultiRoomSong
	switch {
	case !needFull:
		next = mergeMultiNames(p.Next, s.next)
		s.haveFullQueue = false
	case fullOK:
		next = mergeMultiNames(full, s.next)
		s.haveFullQueue = true
	case !shouldFetch && s.haveFullQueue:
		// Heartbeats only carry a 4-song preview; keep the full queue we already fetched.
		next = s.next
	default:
		if !songChanged && !previewChanged && s.haveFullQueue && len(s.next) >= len(p.Next) {
			next = s.next
		} else {
			next = mergeMultiNames(p.Next, s.next)
		}
		s.haveFullQueue = false
	}
	// The requester and system flag determine who can remove each entry, while
	// inline RcmdName is omitted by heartbeats and must not look like a change.
	listChanged := !sameMultiQueue(next, s.next)

	// Check whether our estimated clock drifted too far from the server's clock.
	drifted := false
	if !songChanged && !s.playAt.IsZero() {
		est := s.playPos + got.Sub(s.playAt)
		if d := est - pos; d > multiDriftLimit || d < -multiDriftLimit {
			drifted = true
		}
	}

	s.version = max(s.version, p.Version)
	s.playSong = p.Play.Song
	s.playBizID = p.Play.BizID
	s.next = next
	s.preview = slices.Clone(p.Next)
	s.waitCount = p.WaitCount
	s.playPos = pos
	s.playDur = dur
	s.playAt = got

	if !force && !songChanged && !listChanged && !p.ForceSync && !drifted {
		return nil, nil
	}
	followPos := pos
	if dt := s.now().Sub(got); dt > 0 {
		followPos += dt
		if dur > 0 && followPos > dur {
			followPos = dur
		}
	}
	return &MultiFollow{
		Play:        *p.Play,
		Next:        slices.Clone(next),
		Position:    followPos,
		Duration:    dur,
		Version:     p.Version,
		ForceSync:   force || p.ForceSync || drifted,
		SongChanged: songChanged,
		ListChanged: listChanged,
	}, nil
}

func sameMultiSong(a, b music.MultiRoomSong) bool {
	return a.Song == b.Song && a.BizID == b.BizID && a.RcmdUID == b.RcmdUID && a.System == b.System
}

func sameMultiQueue(a, b []music.MultiRoomSong) bool {
	return slices.EqualFunc(a, b, sameMultiSong)
}

// mergeMultiNames keeps inline requester names from the previous snapshot when
// a heartbeat omits them, so UI rows do not lose names or flicker between polls.
func mergeMultiNames(next, prev []music.MultiRoomSong) []music.MultiRoomSong {
	if len(next) == 0 {
		return nil
	}
	out := slices.Clone(next)
	for i := range out {
		if out[i].RcmdName != "" || out[i].RcmdUID == "" {
			continue
		}
		for _, old := range prev {
			if old.RcmdName == "" {
				continue
			}
			if out[i].BizID != "" && old.BizID == out[i].BizID && old.RcmdUID == out[i].RcmdUID {
				out[i].RcmdName = old.RcmdName
				break
			}
			if out[i].BizID == "" && old.Song == out[i].Song && old.RcmdUID == out[i].RcmdUID {
				out[i].RcmdName = old.RcmdName
				break
			}
		}
	}
	return out
}

func (s *MultiSession) cloneRoomLocked() MultiRoom {
	r := s.room
	r.Members = slices.Clone(r.Members)
	r.Requesters = slices.Clone(r.Requesters)
	return r
}

// resetLocked puts the session in no room, and ends its generation: a call
// that is on its way to the server is dropped when it comes back.
func (s *MultiSession) resetLocked() {
	s.clearLocked()
	s.gen++
}

// clearLocked puts the session in no room, as it is.
func (s *MultiSession) clearLocked() {
	s.room = MultiRoom{}
	s.version = 0
	s.playSong, s.playBizID, s.next = "", "", nil
	s.preview, s.waitCount, s.haveFullQueue = nil, 0, false
	s.playPos, s.playDur, s.playAt = 0, 0, time.Time{}
	s.nextStatus = time.Time{}
	s.beatEvery = 0
	s.failures = 0
}

// noteFailure counts err as a failed call; a room the source says is gone
// ends here. A call that belongs to a room that has been dropped is counted
// for nothing.
func (s *MultiSession) noteFailure(gen int64, err error) error {
	if err == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gen != gen {
		return ErrEnded
	}
	if errors.Is(err, music.ErrRoomEnded) {
		s.resetLocked()
		return ErrEnded
	}
	s.failures++
	return err
}

func halfRTT(sent, got time.Time) time.Duration {
	if d := got.Sub(sent); d > 0 && d < 10*time.Second {
		return d / 2
	}
	return 0
}

// String shows the multi-person room for logs.
func (r MultiRoom) String() string {
	return fmt.Sprintf("multi room %s creator %s online %d members %d", r.ID, r.Creator, r.OnlineCount, len(r.Members))
}
