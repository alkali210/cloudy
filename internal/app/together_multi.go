package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/player"
	"github.com/nya-owo/cloudy/internal/together"
)

// newMultiTogetherSession is the multi-person room session of an account.
var newMultiTogetherSession = func(me string) *together.MultiSession {
	ext := accountExtensions().MultiTogether
	if ext == nil {
		return nil
	}
	return together.NewMulti(ext, me, time.Now)
}

// hasTwoTogether reports whether the signed-in account's source supports
// two-person listening rooms.
func (a *app) hasTwoTogether() bool {
	return a.together.s != nil || accountExtensions().Together != nil
}

// hasMultiTogether reports whether the signed-in account's source supports
// multi-person listening rooms.
func (a *app) hasMultiTogether() bool {
	return a.together.ms != nil || accountExtensions().MultiTogether != nil
}

// hasAnyTogether reports whether the signed-in account's source supports either
// two-person or multi-person listening rooms.
func (a *app) hasAnyTogether() bool {
	return a.hasTwoTogether() || a.hasMultiTogether()
}

// togetherUseMulti reports whether starting a new room should open a
// multi-person room: either the user selected 多人, or the source supports
// multi-person rooms alone.
func (a *app) togetherUseMulti() bool {
	return a.hasMultiTogether() && (a.together.createMode == 1 || !a.hasTwoTogether())
}

// inMultiTogether reports whether the listener is currently in a multi-person room.
func (a *app) inMultiTogether() bool {
	return a.together.in && a.together.multi
}

// togetherMultiIsHost reports whether the signed-in listener is the creator/host
// of the active multi-person room.
func (a *app) togetherMultiIsHost() bool {
	t := &a.together
	return t.in && t.multi && a.profile != nil && t.mroom.Creator != "" && t.mroom.Creator == a.profile.ID
}

// togetherMultiCanSwitch reports whether the listener may switch songs in the
// active multi-person room.
func (a *app) togetherMultiCanSwitch() bool {
	return a.togetherMultiIsHost() && a.together.mroom.Permission.SwitchSong
}

// togetherMultiCanTop reports whether the listener may top/promote queued songs
// in the active multi-person room. NetEase allows non-hosts to top songs when
// the server permission grants it.
func (a *app) togetherMultiCanTop() bool {
	t := &a.together
	return t.in && t.multi && t.mroom.Permission.TopSong
}

// togetherMultiCanAdd reports whether the listener may request/add songs in the
// active multi-person room.
func (a *app) togetherMultiCanAdd() bool {
	t := &a.together
	return t.in && t.multi && (a.togetherMultiIsHost() || t.mroom.Permission.AddSong)
}

// A recommendation belongs to its requester, not to the host. Recheck the
// live queue in case the song advanced while a context menu was open.
func (a *app) togetherMultiCanRemove(s music.MultiRoomSong) bool {
	t := &a.together
	if !a.inMultiTogether() || a.profile == nil || a.profile.ID == "" || s.System || s.RcmdUID != a.profile.ID ||
		s.Song == "" || strings.TrimSpace(s.BizID) == "" || s.BizID == t.mcur.BizID {
		return false
	}
	for _, entry := range t.mqueue {
		if entry.BizID == s.BizID {
			return entry.Song == s.Song && entry.RcmdUID == s.RcmdUID && !entry.System
		}
	}
	return false
}

// Queue index zero plays now. Missing details may leave gaps in the room
// list, and two requests for the same song have different business IDs.
func (a *app) togetherMultiQueueAt(index int) (music.MultiRoomSong, bool) {
	t := &a.together
	q := a.pl.Queue()
	entries := t.mshared
	if len(q) == len(t.mqueue)+1 {
		entries = t.mqueue
	}
	if !a.inMultiTogether() || index <= 0 || index >= len(q) || len(entries)+1 != len(q) || q[0].ID != t.mcur.Song {
		return music.MultiRoomSong{}, false
	}
	s := entries[index-1]
	return s, s.Song == q[index].ID
}

func (a *app) togetherMultiRemoveSong(s music.MultiRoomSong) {
	if a.togetherMultiCanRemove(s) {
		a.togetherMultiOperate(music.MultiSongOp{Type: music.MultiOpRemove, Song: s.Song, BizID: s.BizID}, "已从房间待播移除")
	}
}

// togetherMultiMedia keeps system controls on the same path as the player bar.
func (a *app) togetherMultiMedia(cmd mygo.MediaCommand, pos time.Duration) bool {
	if !a.inMultiTogether() {
		return false
	}
	switch cmd {
	case mygo.MediaNext:
		a.controlNext()
	case mygo.MediaPrevious:
		a.controlPrev()
	case mygo.MediaSeek:
		a.controlSeek(pos)
	default:
		return false // Play and pause still act locally.
	}
	return true
}

// controlNext advances to the next track, routing through the multi-person room
// when active so non-hosts cannot desync local playback.
func (a *app) controlNext() {
	if a.inMultiTogether() {
		if a.togetherMultiCanSwitch() {
			a.togetherMultiSwitchSong()
		} else {
			a.say("together", "仅房主可直接切歌")
		}
		return
	}
	a.pl.Next()
}

// controlPrev goes to the previous track, disabled in multi-person rooms whose
// server-driven queue only moves forward.
func (a *app) controlPrev() {
	if a.inMultiTogether() {
		a.say("together", "多人一起听不支持上一首")
		return
	}
	a.pl.Prev()
}

// controlCycleMode cycles playback mode, disabled in multi-person rooms.
func (a *app) controlCycleMode() {
	if a.inMultiTogether() {
		a.say("together", "多人一起听由房间队列控制播放顺序")
		return
	}
	a.say("mode", a.pl.CycleMode().Name())
}

// controlSeek seeks within the current track, disabled in multi-person rooms
// because playback progress is strictly synchronized by the server.
func (a *app) controlSeek(to time.Duration) {
	if a.inMultiTogether() {
		return
	}
	a.pl.Seek(to)
}

// togetherMultiInterceptTrack handles selecting a single track while in a
// multi-person room (for both host and non-host): instead of replacing local
// playback, a shareable song is recommended/added to the room.
func (a *app) togetherMultiInterceptTrack(tr music.Track) bool {
	if !a.inMultiTogether() {
		return false
	}
	if !shareable(&tr) {
		a.say("together", "多人一起听中不能直接播放其他歌曲，退出房间后再试")
		return true
	}
	if !a.togetherMultiCanAdd() {
		a.say("together", "当前多人房间暂不支持点歌")
		return true
	}
	a.togetherMultiAddSong(tr)
	return true
}

// togetherMultiBlockListPlay prevents starting a playlist, album, radio, or
// podcast while in a multi-person room (for both host and non-host).
func (a *app) togetherMultiBlockListPlay() bool {
	if !a.inMultiTogether() {
		return false
	}
	a.say("together", "多人一起听中不能直接播放歌单，请点选单曲推荐到房间")
	return true
}

// togetherMultiJumpQueue blocks direct jumps to a queued song in Now Playing's
// 选歌 wall, the queue pane or the mini queue while in a multi-person room.
func (a *app) togetherMultiJumpQueue() bool {
	if !a.inMultiTogether() {
		return false
	}
	a.say("together", "多人一起听由房间队列顺序播放，暂不支持直接点选切歌")
	return true
}

// isMultiTogetherLink reports whether link is an explicit multi-person share URL.
func isMultiTogetherLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Host, "st.music.163.com") {
		return false
	}
	p := strings.TrimSuffix(u.Path, "/")
	return p == "/listen-together/multishare" || p == "/listen-together/multishare/index.html"
}

// togetherMultiCreate opens a multi-person listening room starting from tr (or
// what currently plays) and copies its invitation link, or invites invite if set.
func (a *app) togetherMultiCreate(tr *music.Track, invite string) {
	t := &a.together
	if t.ms == nil || t.busy != "" || t.in {
		return
	}
	var chosen *music.Track
	if tr != nil && shareable(tr) {
		copyTr := *tr
		chosen = &copyTr
	} else if cur := a.pl.Current(); shareable(cur) {
		copyCur := *cur
		chosen = &copyCur
	}
	if chosen == nil {
		a.say("together", "这首歌不能一起听，换一首"+accountSourceName()+"上的歌试试")
		return
	}
	// Only a confirmed room snapshot may replace the listener's queue.
	pos := time.Duration(0)
	if cur := a.pl.Current(); cur != nil && cur.Ref() == chosen.Ref() {
		pos = a.pl.Position()
	}
	var invites []string
	if invite != "" {
		invites = []string{invite}
	}
	t.busy = "create"
	gen, account, ms := t.gen, a.accountGen, t.ms
	songID := chosen.ID
	go func() {
		room, follow, err := ms.Create(songID, nil, pos, invites)
		restored := false
		if errors.Is(err, together.ErrInRoom) {
			if r, f, ok, rerr := ms.Restore(); rerr == nil && ok {
				room, follow, err, restored = r, f, nil, true
			}
		}
		a.post(func() {
			if account != a.accountGen {
				return
			}
			a.togetherMultiCreated(gen, *chosen, invite, room, follow, err, restored)
		})
	}()
	a.redraw()
}

func (a *app) togetherMultiCreated(gen int, chosen music.Track, invite string, room together.MultiRoom, follow *together.MultiFollow, err error, restored bool) {
	t := &a.together
	if gen != t.gen {
		return
	}
	t.busy = ""
	if t.in {
		return
	}
	if err != nil || room.ID == "" {
		msg := "没能建好多人房间，稍后再试"
		if errors.Is(err, music.ErrRefused) && music.Reason(err) != "" {
			msg = music.Reason(err)
		}
		a.say("together", msg)
		return
	}
	if restored {
		a.togetherMultiEnter(room, follow, false)
		a.say("together", "已恢复当前进行中的多人一起听")
		return
	}
	t.mtracks = map[string]music.Track{chosen.ID: chosen}
	a.togetherMultiEnter(room, follow, false)
	if invite != "" {
		t.invited[invite] = true
		a.say("together", "已创建多人一起听并发出邀请")
		return
	}
	a.togetherCopyLink()
}

// togetherMultiJoin joins the multi-person room named by link.
func (a *app) togetherMultiJoin(link string) {
	t := &a.together
	if t.ms == nil || t.busy != "" || t.in {
		return
	}
	t.busy = "join"
	gen, account, ms := t.gen, a.accountGen, t.ms
	go func() {
		room, follow, err := ms.Join(link)
		restored := false
		if err != nil && !errors.Is(err, music.ErrFollowRoom) && !errors.Is(err, music.ErrUnavailable) {
			if r, f, ok, rerr := ms.Restore(); rerr == nil && ok {
				room, follow, err, restored = r, f, nil, true
			}
		}
		a.post(func() {
			if gen != a.together.gen || account != a.accountGen {
				return
			}
			a.together.busy = ""
			if a.together.in {
				return
			}
			switch {
			case errors.Is(err, music.ErrFollowRoom):
				a.say("together", "这是跟听房间的链接，暂不支持加入")
			case errors.Is(err, music.ErrRefused):
				msg := music.Reason(err)
				if msg == "" {
					msg = "加入多人房间失败"
				}
				a.say("together", msg)
			case err != nil || room.ID == "":
				a.say("together", "加入失败：链接可能已经过期，请对方重新发一次")
			default:
				a.together.pasting, a.together.link, a.together.clip = false, "", ""
				a.togetherMultiEnter(room, follow, false)
				if restored {
					a.say("together", "已恢复当前进行中的多人一起听")
				} else {
					a.say("together", "已加入多人一起听")
				}
			}
		})
	}()
	a.redraw()
}

// togetherMultiInvite invites a friend into the active multi-person room.
func (a *app) togetherMultiInvite(user string) {
	t := &a.together
	if !t.in || !t.multi || t.ms == nil || t.invited[user] || t.busy != "" {
		return
	}
	t.busy = "invite"
	gen, ms := t.gen, t.ms
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		err := ms.Invite(ctx, []string{user})
		a.post(func() {
			if gen != a.together.gen {
				return
			}
			a.together.busy = ""
			if err != nil {
				a.say("together", "邀请没发出去，可以复制链接发给对方")
				return
			}
			a.together.invited[user] = true
			a.say("together", "已邀请，对方会在私信里收到")
		})
	}()
	a.redraw()
}

// togetherMultiLeave leaves the active multi-person room.
func (a *app) togetherMultiLeave() {
	t := &a.together
	if !t.in || !t.multi || t.busy == "leave" {
		return
	}
	t.busy = "leave"
	a.togetherStop()
	t.gen++
	gen, ms := t.gen, t.ms
	end := togetherEnd{
		partner: "多人一起听",
		songs:   int64(t.songs),
	}
	if !t.since.IsZero() {
		end.length = time.Since(t.since)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		type result struct {
			d   time.Duration
			err error
		}
		done := make(chan result, 1)
		go func() {
			d, err := ms.Leave(ctx)
			done <- result{d, err}
		}()
		var left result
		select {
		case left = <-done:
		case <-ctx.Done():
			left.err = ctx.Err()
		}
		expired := ctx.Err() != nil
		a.post(func() {
			if gen != a.together.gen {
				return
			}
			if expired && a.profile != nil {
				a.together.ms = newMultiTogetherSession(a.profile.ID)
			}
			a.together.busy = ""
			end.length = max(end.length, left.d)
			a.togetherLeft(end)
			if left.err != nil && !errors.Is(left.err, together.ErrEnded) {
				a.say("together", "已在本机退出，未能确认服务器已退出房间")
			}
		})
	}()
	a.redraw()
}

// togetherMultiEnter enters room and starts its polling loop.
func (a *app) togetherMultiEnter(room together.MultiRoom, follow *together.MultiFollow, quiet bool) {
	t := &a.together
	a.togetherStop()
	t.pasting, t.link, t.clip = false, "", ""
	t.in, t.multi, t.mroom, t.fresh, t.mlocalPaused = true, true, room, true, false
	t.friendsOpen, t.friendsQuery = false, ""
	t.mmembers, t.mmembersRoom, t.mmembersAt, t.mmembersAsking = nil, "", time.Time{}, false
	t.mredHeart = ""
	t.mcur, t.mqueue, t.mvoted = music.MultiRoomSong{}, nil, ""
	t.musers, t.muserAsked = map[string]music.User{}, map[string]bool{}
	t.mliked, t.mtopped = map[string]bool{}, map[string]bool{}
	a.togetherMultiRememberRoom(room)
	if t.mtracks == nil {
		t.mtracks = map[string]music.Track{}
	}
	if t.invited == nil {
		t.invited = map[string]bool{}
	}
	t.since = time.Now()
	if room.OnlineSeconds > 0 {
		t.since = t.since.Add(-time.Duration(room.OnlineSeconds) * time.Second)
	}
	t.songs = 1
	t.stop = make(chan struct{})
	go a.togetherMultiLoop(t.gen, t.ms, t.stop)
	a.roomHistory(false)
	a.refreshMultiMembers(true)
	if follow != nil {
		a.togetherMultiFollow(t.gen, follow, true)
	}
	if quiet {
		a.say("together", "多人一起听还在继续")
	}
	a.redraw()
}

// togetherMultiLoop polls the multi-person room on its schedule.
func (a *app) togetherMultiLoop(gen int, ms *together.MultiSession, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		case <-time.After(ms.Delay()):
		}
		select {
		case <-stop:
			return
		default:
		}
		f, err := ms.Poll()
		room, ok := ms.Room()
		slow := err != nil && ms.Delay() > 4*time.Second
		a.onMain(func() { a.togetherMultiPolled(gen, f, err, room, ok, slow) })
	}
}

func (a *app) togetherMultiPolled(gen int, f *together.MultiFollow, err error, room together.MultiRoom, ok, slow bool) {
	t := &a.together
	if gen != t.gen || !t.in || !t.multi {
		return
	}
	if errors.Is(err, together.ErrEnded) {
		end := togetherEnd{partner: "多人一起听", left: true, songs: int64(t.songs)}
		if !t.since.IsZero() {
			end.length = time.Since(t.since)
		}
		a.togetherLeft(end)
		return
	}
	changed := t.unstable != slow || (ok && !sameMultiRoom(t.mroom, room))
	t.unstable = slow
	if ok {
		prevCount := t.mroom.OnlineCount
		t.mroom = room
		a.togetherMultiRememberRoom(room)
		if prevCount <= 1 && room.OnlineCount > 1 {
			a.say("together", fmt.Sprintf("已有 %d 人一起听", room.OnlineCount))
		}
		if room.OnlineCount != prevCount {
			a.refreshMultiMembers(false)
		}
	}
	if f != nil {
		a.togetherMultiFollow(gen, f, t.fresh)
	} else if t.mpending != nil && !t.mresolving {
		// Poll need not repeat an unchanged snapshot after a failed lookup.
		a.togetherMultiFollow(gen, t.mpending, t.fresh)
	}
	if err == nil && t.ms != nil && !t.mlocalPaused && !a.pl.Loading() && a.pl.Playing() {
		song, pos, _ := t.ms.Position()
		if song != "" && song == roomSong(a.pl.Current()) && (a.pl.Position()-pos).Abs() > 3*time.Second {
			t.applying = true
			a.pl.Seek(pos)
			t.applying = false
		}
	}
	if changed {
		a.redraw()
	}
}

func sameMultiRoom(a, b together.MultiRoom) bool {
	if a.ID != b.ID || a.ChatID != b.ChatID || a.Creator != b.Creator || a.OnlineCount != b.OnlineCount || a.StatusText != b.StatusText ||
		a.Permission != b.Permission || len(a.Members) != len(b.Members) || len(a.Requesters) != len(b.Requesters) ||
		!a.NextAddAt.Equal(b.NextAddAt) {
		return false
	}
	for i := range a.Members {
		if a.Members[i] != b.Members[i] {
			return false
		}
	}
	for i := range a.Requesters {
		if a.Requesters[i] != b.Requesters[i] {
			return false
		}
	}
	return true
}

// togetherMultiFollow resolves any unknown tracks in f and applies them to the player.
func (a *app) togetherMultiFollow(gen int, f *together.MultiFollow, fresh bool) {
	t := &a.together
	if gen != t.gen || !a.inMultiTogether() || f == nil || f.Play.Song == "" || (f.Version > 0 && f.Version < t.mversion) {
		return
	}
	t.mversion = max(t.mversion, f.Version)
	t.mpending, t.mresolving = nil, false
	t.fresh = t.fresh || fresh
	if t.mtracks == nil {
		t.mtracks = map[string]music.Track{}
	}
	for _, tr := range a.pl.Queue() {
		if shareable(&tr) {
			t.mtracks[tr.ID] = tr
		}
	}
	var ids []string
	ids = append(ids, f.Play.Song)
	for _, ns := range f.Next {
		if ns.Song != "" {
			ids = append(ids, ns.Song)
		}
	}
	var missing []string
	for _, id := range ids {
		if _, ok := t.mtracks[id]; !ok && !slices.Contains(missing, id) {
			missing = append(missing, id)
		}
	}
	// Don't hold up a known current song while fetching the rest of the queue.
	if _, ok := t.mtracks[f.Play.Song]; ok {
		a.togetherMultiPlay(f, t.fresh)
	}
	if len(missing) == 0 {
		return
	}
	// Even two updates with the same server version have distinct identities.
	pending := *f
	if _, ok := t.mtracks[f.Play.Song]; ok {
		pending.SongChanged, pending.ForceSync = false, false
	}
	pending.ListChanged = true
	t.mpending, t.mresolving = &pending, true
	source := accountSource()
	go func() {
		tracks, _ := sourceDetails(source, missing)
		a.post(func() { a.togetherMultiResolved(gen, &pending, missing, tracks) })
	}()
}

// togetherMultiResolved keeps incomplete snapshots for the next poll, never
// substituting a queued song for a current song whose details are missing.
func (a *app) togetherMultiResolved(gen int, f *together.MultiFollow, missing []string, tracks []music.Track) {
	t := &a.together
	if gen != t.gen || !a.inMultiTogether() || t.mpending != f {
		return
	}
	t.mresolving = false
	for _, tr := range tracks {
		if shareable(&tr) {
			t.mtracks[tr.ID] = tr
		}
	}
	if _, ok := t.mtracks[f.Play.Song]; !ok {
		a.say("together", "房间里的歌没能载入，稍后会再试")
		return
	}
	a.togetherMultiPlay(f, t.fresh)
	for _, id := range missing {
		if _, ok := t.mtracks[id]; !ok {
			f.SongChanged, f.ForceSync = false, false
			return
		}
	}
	t.mpending = nil
}

func (a *app) togetherMultiPlay(f *together.MultiFollow, fresh bool) {
	t := &a.together
	if !t.in || !t.multi || f == nil || f.Play.Song == "" {
		return
	}
	current, ok := t.mtracks[f.Play.Song]
	if !ok {
		return
	}
	t.fresh = false
	prevSong := t.mcur.Song
	if prevSong != f.Play.Song || t.mcur.BizID != f.Play.BizID {
		t.mredHeart, t.mvoted = "", ""
	}
	t.mcur = f.Play
	t.mqueue = slices.Clone(f.Next)
	a.togetherMultiRememberSongs(t.mcur, t.mqueue)

	tracks := []music.Track{current}
	entries := make([]music.MultiRoomSong, 0, len(f.Next))
	for _, ns := range f.Next {
		if tr, ok := t.mtracks[ns.Song]; ok {
			tracks = append(tracks, tr)
			entries = append(entries, ns)
		}
	}

	t.applying = true
	defer func() { t.applying = false }()
	pos := f.Position
	if t.ms != nil {
		// Metadata may have taken seconds to arrive. Use the live clock.
		if song, live, _ := t.ms.Position(); song == f.Play.Song {
			pos = live
		}
	}
	same := roomSong(a.pl.Current()) == f.Play.Song
	playing := !t.mlocalPaused
	if f.SongChanged || f.ListChanged || !same || fresh || !sameMultiRoomSongs(entries, t.mshared) {
		t.mshared = entries
		a.pl.Share(tracks, nil, player.ModeLoop, 0, pos, playing)
	}
	// Share retains an already loaded track, including its old pause and position.
	if same && playing && (fresh || f.ForceSync || f.SongChanged) {
		a.pl.Seek(pos)
		a.pl.SetPlaying(true)
	}
	if prevSong != "" && prevSong != f.Play.Song && !fresh {
		t.songs++
		if current.Name != "" {
			a.say("together", "房间切到了《"+current.Name+"》")
		}
	}
	a.redraw()
}

// togetherMultiResumeSync clears a local pause and jumps back to the room's live clock.
func (a *app) togetherMultiResumeSync() {
	t := &a.together
	if !t.in || !t.multi || t.ms == nil {
		return
	}
	t.mlocalPaused = false
	song, pos, _ := t.ms.Position()
	if song != "" {
		t.applying = true
		if cur := a.pl.Current(); cur != nil && roomSong(cur) == song {
			a.pl.Seek(pos)
			a.pl.SetPlaying(true)
		} else if tr, ok := t.mtracks[song]; ok {
			a.pl.Share([]music.Track{tr}, nil, player.ModeLoop, 0, pos, true)
		}
		t.applying = false
	}
	a.redraw()
}

// A personal save can outlive both the request playing and the room itself.
// Capture the target at the click, before debounce, then compare it at confirmation.
type roomHeart struct {
	accountGen, gen int
	user, room, biz string
}

func (a *app) currentRoomHeart(id music.Ref) roomHeart {
	t := &a.together
	if !t.in || !t.multi || t.ms == nil || t.busy == "leave" || t.mroom.ID == "" ||
		a.profile == nil || a.profile.ID == "" || id.Source != accountSource() || id.ID == "" ||
		t.mcur.Song != id.ID || strings.TrimSpace(t.mcur.BizID) == "" {
		return roomHeart{}
	}
	tr := a.pl.Current()
	if roomSong(tr) != id.ID || tr.Unavailable || tr.HasBadge(music.BadgePreview) {
		return roomHeart{}
	}
	return roomHeart{a.accountGen, t.gen, a.profile.ID, t.mroom.ID, t.mcur.BizID}
}

func (a *app) reportRoomHeart(id music.Ref, target roomHeart) {
	t := &a.together
	if target.biz == "" || t.mredHeart == target.biz || target != a.currentRoomHeart(id) {
		return
	}
	// Even a timeout may have published the activity. Never retry on this entry.
	t.mredHeart = target.biz
	ms, stop := t.ms, t.stop
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if ms.RedHeart(ctx, stop, target.room, id.ID, target.biz) {
			a.onMain(func() {
				if t.stop == stop && t.gen == target.gen && a.accountGen == target.accountGen && t.in && t.multi {
					a.roomActivity(time.Now())
				}
			})
		}
	}()
}

// A menu can stay open across a track change or a new room. Bind the
// vote to the exact request shown when it opened, including repeats.
type skipVote struct {
	gen             int
	room, song, biz string
}

func (a *app) currentSkipVote() skipVote {
	t := &a.together
	if !a.inMultiTogether() || t.ms == nil || a.profile == nil || !t.mroom.CanVoteSkip(a.profile.ID, t.mcur.BizID) ||
		t.mcur.Song == "" || t.mcur.Song != roomSong(a.pl.Current()) {
		return skipVote{}
	}
	return skipVote{t.gen, t.mroom.ID, t.mcur.Song, t.mcur.BizID}
}

func (a *app) voteToSkip(v skipVote) {
	if v.biz == "" || a.together.mvoted == v.biz {
		return
	}
	if v != a.currentSkipVote() {
		a.say("together", "房间状态已更新，未提交投票")
		return
	}
	a.togetherMultiOperate(music.MultiSongOp{Type: music.MultiOpSwitch, Vote: true, Song: v.song, BizID: v.biz}, "已提交切歌投票")
}

// togetherMultiOperate sends a song operation and applies the room's answer.
func (a *app) togetherMultiOperate(op music.MultiSongOp, okMsg string) {
	t := &a.together
	if !t.in || !t.multi || t.ms == nil || t.busy != "" {
		return
	}
	t.busy = "op"
	gen, ms := t.gen, t.ms
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		follow, msg, err := ms.Operate(ctx, op)
		if (op.Type == music.MultiOpAdd || op.Type == music.MultiOpTop || op.Type == music.MultiOpRemove) && err == nil && follow == nil {
			// A successful queue mutation may be acknowledged without a full queue snapshot.
			// Refresh immediately under ctx, without treating a failed refresh as a failed op.
			var refreshErr error
			follow, refreshErr = ms.Refresh(ctx)
			if errors.Is(refreshErr, together.ErrEnded) {
				err = refreshErr
			} else if refreshErr != nil && op.Type == music.MultiOpRemove {
				msg = "已移除，待播列表稍后刷新"
			}
		}
		room, hasRoom := ms.Room()
		a.post(func() {
			if gen != a.together.gen || !a.together.in || !a.together.multi {
				return
			}
			a.together.busy = ""
			if hasRoom {
				a.together.mroom = room
				a.togetherMultiRememberRoom(room)
			}
			if follow != nil {
				a.togetherMultiFollow(gen, follow, false)
			}
			// A late receipt must not overwrite the new song's announcement
			// or mark its request as voted on.
			if op.Vote && !errors.Is(err, together.ErrEnded) {
				cur := a.together.mcur
				if cur.Song != op.Song || cur.BizID != op.BizID || (follow != nil && follow.SongChanged) {
					return
				}
			}
			if err != nil {
				if errors.Is(err, together.ErrEnded) {
					end := togetherEnd{partner: "多人一起听", left: true, songs: int64(a.together.songs)}
					a.togetherLeft(end)
					return
				}
				if msg == "" {
					msg = music.Reason(err)
				}
				if msg == "" {
					msg = "操作失败，稍后再试"
				}
				a.togetherMultiMarkIfAlready(op, msg)
				a.say("together", msg)
				return
			}
			if op.Vote {
				a.together.mvoted = op.BizID
			}
			a.togetherMultiMarkDone(op)
			a.roomActivity(time.Now())
			if msg != "" {
				a.say("together", msg)
			} else if okMsg != "" {
				a.say("together", okMsg)
			}
		})
	}()
	a.redraw()
}

func (a *app) togetherMultiAddSong(tr music.Track) {
	if !a.togetherMultiCanAdd() || !shareable(&tr) {
		a.say("together", "这首歌不能点到一起听里")
		return
	}
	if a.together.mtracks == nil {
		a.together.mtracks = map[string]music.Track{}
	}
	a.together.mtracks[tr.ID] = tr
	a.togetherMultiOperate(music.MultiSongOp{Type: music.MultiOpAdd, Song: tr.ID}, "已点歌《"+tr.Name+"》")
}

func (a *app) togetherMultiTopSong(s music.MultiRoomSong) {
	if !a.togetherMultiCanTop() || s.Song == "" || s.BizID == "" {
		return
	}
	if a.togetherMultiTopped(s) {
		return
	}
	name := s.Song
	if tr, ok := a.together.mtracks[s.Song]; ok && tr.Name != "" {
		name = "《" + tr.Name + "》"
	}
	a.togetherMultiOperate(music.MultiSongOp{Type: music.MultiOpTop, Song: s.Song, BizID: s.BizID}, "已顶歌 "+name)
}

func (a *app) togetherMultiSwitchSong() {
	cur := a.together.mcur
	if !a.togetherMultiCanSwitch() || cur.Song == "" {
		return
	}
	a.togetherMultiOperate(music.MultiSongOp{Type: music.MultiOpSwitch, Song: cur.Song, BizID: cur.BizID}, "已切歌")
}

func (a *app) togetherMultiLikeSong() {
	cur := a.together.mcur
	if cur.Song == "" || a.togetherMultiLiked(cur) {
		return
	}
	a.togetherMultiOperate(music.MultiSongOp{Type: music.MultiOpLike, Song: cur.Song, BizID: cur.BizID}, "已点赞当前歌曲")
}

func multiSongKey(s music.MultiRoomSong) string {
	if s.BizID != "" {
		return s.BizID
	}
	return s.Song
}

func sameMultiRoomSongs(a, b []music.MultiRoomSong) bool {
	return slices.EqualFunc(a, b, func(x, y music.MultiRoomSong) bool {
		return x.Song == y.Song && x.BizID == y.BizID && x.RcmdUID == y.RcmdUID && x.System == y.System
	})
}

func multiOpSongKey(op music.MultiSongOp) string {
	if op.BizID != "" {
		return op.BizID
	}
	return op.Song
}

func (a *app) togetherMultiLiked(s music.MultiRoomSong) bool {
	key := multiSongKey(s)
	return key != "" && a.together.mliked[key]
}

func (a *app) togetherMultiTopped(s music.MultiRoomSong) bool {
	key := multiSongKey(s)
	return key != "" && a.together.mtopped[key]
}

func (a *app) togetherMultiMarkDone(op music.MultiSongOp) {
	key := multiOpSongKey(op)
	if key == "" {
		return
	}
	t := &a.together
	switch op.Type {
	case music.MultiOpLike:
		if t.mliked == nil {
			t.mliked = map[string]bool{}
		}
		t.mliked[key] = true
	case music.MultiOpTop:
		if t.mtopped == nil {
			t.mtopped = map[string]bool{}
		}
		t.mtopped[key] = true
	}
}

func (a *app) togetherMultiMarkIfAlready(op music.MultiSongOp, msg string) {
	switch op.Type {
	case music.MultiOpTop:
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "up") || strings.Contains(msg, "顶过") || strings.Contains(msg, "已顶") {
			a.togetherMultiMarkDone(op)
		}
	case music.MultiOpLike:
		if strings.Contains(msg, "赞过") || strings.Contains(msg, "点过") || strings.Contains(msg, "已赞") {
			a.togetherMultiMarkDone(op)
		}
	}
}

// togetherMultiTrackName returns the display title (and artist) for a song ID in the room.
func (a *app) togetherMultiTrackName(songID string) (string, string) {
	if tr, ok := a.together.mtracks[songID]; ok {
		return tr.Name, tr.ArtistNames()
	}
	if cur := a.pl.Current(); cur != nil && roomSong(cur) == songID {
		return cur.Name, cur.ArtistNames()
	}
	return "歌曲 " + songID, ""
}

// togetherMultiRememberRoom caches member and requester profiles so nicknames
// stay available even after a member leaves the room.
func (a *app) togetherMultiRememberRoom(room together.MultiRoom) {
	t := &a.together
	if t.musers == nil {
		t.musers = map[string]music.User{}
	}
	for _, list := range [][]music.User{room.Members, room.Requesters} {
		for _, u := range list {
			if u.ID == "" || u.Name == "" {
				continue
			}
			if prev, ok := t.musers[u.ID]; ok && u.ImageURL == "" {
				u.ImageURL = prev.ImageURL
			}
			t.musers[u.ID] = u
		}
	}
}

// togetherMultiRememberSongs caches any inline requester names carried by room
// songs and lazily looks up unknown requester IDs via the account's Social ext.
func (a *app) togetherMultiRememberSongs(cur music.MultiRoomSong, next []music.MultiRoomSong) {
	t := &a.together
	if t.musers == nil {
		t.musers = map[string]music.User{}
	}
	all := make([]music.MultiRoomSong, 0, 1+len(next))
	if cur.Song != "" {
		all = append(all, cur)
	}
	all = append(all, next...)
	var unknown []string
	for _, s := range all {
		if s.System || s.RcmdUID == "" {
			continue
		}
		if s.RcmdName != "" {
			u := t.musers[s.RcmdUID]
			u.ID, u.Name = s.RcmdUID, s.RcmdName
			t.musers[s.RcmdUID] = u
			continue
		}
		if a.togetherMultiUserName(s.RcmdUID) != "" {
			continue
		}
		if !slices.Contains(unknown, s.RcmdUID) {
			unknown = append(unknown, s.RcmdUID)
		}
	}
	if len(unknown) == 0 {
		return
	}
	social := accountExtensions().Social
	if social == nil {
		return
	}
	if t.muserAsked == nil {
		t.muserAsked = map[string]bool{}
	}
	gen := t.gen
	for _, uid := range unknown {
		if t.muserAsked[uid] {
			continue
		}
		t.muserAsked[uid] = true
		uid := uid
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			u, err := social.User(ctx, uid)
			if err != nil || u == nil || u.Name == "" {
				return
			}
			got := *u
			if got.ID == "" {
				got.ID = uid
			}
			a.post(func() { a.togetherMultiUserResolved(gen, got) })
		}()
	}
}

func (a *app) togetherMultiUserResolved(gen int, u music.User) {
	if gen != a.together.gen || !a.inMultiTogether() || u.ID == "" || u.Name == "" {
		return
	}
	if a.together.musers == nil {
		a.together.musers = map[string]music.User{}
	}
	if prev, ok := a.together.musers[u.ID]; ok && u.ImageURL == "" {
		u.ImageURL = prev.ImageURL
	}
	a.together.musers[u.ID] = u
	a.redraw()
}

func (a *app) togetherMultiUserName(uid string) string {
	if uid == "" {
		return ""
	}
	if a.profile != nil && a.profile.ID == uid {
		return a.profile.Name
	}
	t := &a.together
	if u, ok := t.musers[uid]; ok && u.Name != "" {
		return u.Name
	}
	for _, u := range t.mroom.Members {
		if u.ID == uid && u.Name != "" {
			return u.Name
		}
	}
	for _, u := range t.mroom.Requesters {
		if u.ID == uid && u.Name != "" {
			return u.Name
		}
	}
	return ""
}

// togetherMultiSongSource formats who requested ms, or "系统推荐" when the room
// recommended it automatically.
func (a *app) togetherMultiSongSource(ms music.MultiRoomSong) string {
	if ms.Song == "" {
		return ""
	}
	if ms.System || ms.RcmdUID == "" {
		return "系统推荐"
	}
	if a.profile != nil && ms.RcmdUID == a.profile.ID {
		return "我点的"
	}
	if ms.RcmdName != "" {
		return ms.RcmdName + " 点的"
	}
	if name := a.togetherMultiUserName(ms.RcmdUID); name != "" {
		return name + " 点的"
	}
	return "好友点的"
}

// togetherMultiSongEntry finds the multi-person room entry for songID.
func (a *app) togetherMultiSongEntry(songID string, playing bool) (music.MultiRoomSong, bool) {
	t := &a.together
	if playing && t.mcur.Song == songID {
		return t.mcur, true
	}
	for _, ms := range t.mqueue {
		if ms.Song == songID {
			return ms, true
		}
	}
	if t.mcur.Song == songID {
		return t.mcur, true
	}
	return music.MultiRoomSong{}, false
}

// togetherMultiPeers returns members of the multi-person room other than the listener.
func (a *app) togetherMultiPeers() []music.User {
	t := &a.together
	if !t.in || !t.multi {
		return nil
	}
	var out []music.User
	for _, m := range a.togetherMultiAllMembers() {
		if a.profile != nil && m.ID == a.profile.ID {
			continue
		}
		out = append(out, m)
	}
	return out
}

// refreshMultiMembers fetches the full active member list for the current
// multi-person room when the source implements MultiMembers.
func (a *app) refreshMultiMembers(force bool) {
	t := &a.together
	if !a.inMultiTogether() || t.mroom.ID == "" || t.mmembersAsking {
		return
	}
	mm, ok := accountExtensions().MultiTogether.(music.MultiMembers)
	if !ok {
		return
	}
	if !force && t.mmembersRoom == t.mroom.ID && time.Since(t.mmembersAt) < 5*time.Second {
		return
	}
	t.mmembersAsking = true
	gen, roomID := t.gen, t.mroom.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		users, err := mm.Members(ctx, roomID)
		a.post(func() {
			if gen != a.together.gen || !a.inMultiTogether() || a.together.mroom.ID != roomID {
				return
			}
			a.together.mmembersAsking = false
			if err != nil {
				return
			}
			a.together.mmembers = users
			a.together.mmembersRoom = roomID
			a.together.mmembersAt = time.Now()
			if a.together.musers == nil {
				a.together.musers = map[string]music.User{}
			}
			for _, u := range users {
				if u.ID == "" || u.Name == "" {
					continue
				}
				if prev, ok := a.together.musers[u.ID]; ok && u.ImageURL == "" {
					u.ImageURL = prev.ImageURL
				}
				a.together.musers[u.ID] = u
			}
			a.redraw()
		})
	}()
}

// togetherMultiAllMembers returns all known active listeners in the current
// multi-person room, ordered with the host first, then self, then peers.
func (a *app) togetherMultiAllMembers() []music.User {
	t := &a.together
	if !a.inMultiTogether() {
		return nil
	}
	var raw []music.User
	seen := map[string]int{}
	add := func(u music.User) {
		if u.ID == "" {
			return
		}
		if a.profile != nil && u.ID == a.profile.ID {
			if u.Name == "" {
				u.Name = a.profile.Name
			}
			if u.ImageURL == "" {
				u.ImageURL = a.profile.ImageURL
			}
		}
		if cached, ok := t.musers[u.ID]; ok {
			if u.Name == "" {
				u.Name = cached.Name
			}
			if u.ImageURL == "" {
				u.ImageURL = cached.ImageURL
			}
		}
		if at, ok := seen[u.ID]; ok {
			if raw[at].Name == "" && u.Name != "" {
				raw[at].Name = u.Name
			}
			if raw[at].ImageURL == "" && u.ImageURL != "" {
				raw[at].ImageURL = u.ImageURL
			}
			return
		}
		seen[u.ID] = len(raw)
		raw = append(raw, u)
	}
	if t.mmembersRoom == t.mroom.ID {
		for _, u := range t.mmembers {
			add(u)
		}
	}
	for _, u := range t.mroom.Members {
		add(u)
	}
	if a.profile != nil && a.profile.ID != "" {
		add(music.User{ID: a.profile.ID, Name: a.profile.Name, ImageURL: a.profile.ImageURL})
	}
	// Order cleanly: host first, then self, then remaining members in order.
	creator := t.mroom.Creator
	selfID := ""
	if a.profile != nil {
		selfID = a.profile.ID
	}
	out := make([]music.User, 0, len(raw))
	picked := map[string]bool{}
	pick := func(id string) {
		if id == "" || picked[id] {
			return
		}
		if at, ok := seen[id]; ok {
			picked[id] = true
			out = append(out, raw[at])
		}
	}
	pick(creator)
	pick(selfID)
	for _, u := range raw {
		if !picked[u.ID] {
			out = append(out, u)
		}
	}
	return out
}

// togetherMultiInRoom reports whether uid is currently listening in the room.
func (a *app) togetherMultiInRoom(uid string) bool {
	if uid == "" || !a.inMultiTogether() {
		return false
	}
	for _, u := range a.togetherMultiAllMembers() {
		if u.ID == uid {
			return true
		}
	}
	return false
}

// openUserProfile closes the Together panel and opens the user's profile page.
func (a *app) openUserProfile(uid string) {
	if uid == "" {
		return
	}
	a.together.open = false
	a.settingsView.open = false
	a.open(route{page: pageUser, ref: accountRef(uid)})
	a.redraw()
}
