package app

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/nya-owo/cloudy/internal/music"
)

func (a *app) roomBodyHeight() float32 { return min(max(a.winHeight()-290, 100), 380) }

func chatTabLabel(n int) string {
	if n > 99 {
		return "聊聊 99+"
	}
	if n > 0 {
		return fmt.Sprintf("聊聊 %d", n)
	}
	return "聊聊"
}

func (a *app) roomChatTabs() {
	c := &a.together.chat
	ui.Row().Style(s.Justify(s.Center), s.Shrink(0), s.Margin(0, 0, 10, 0)).Children(func() {
		by(func() int { return min(c.unread, 100) }, func(n int) {
			a.segmented(func() int { return c.tab }, func(i int) {
				c.tab = i
				if i == 1 {
					c.unread = 0
					a.refreshRoomHistory(time.Now())
				}
			}, "队列", chatTabLabel(n))
		})
	})
}

// The motion setting can change while the chat is still on screen.
func (a *app) chatTransition(on func() bool, full, lite ui.Animation) func() float32 {
	k := ui.NewAnimated(b2f(ui.Untrack(on)), full)
	follow(on, func(to, _ bool) {
		switch a.motion {
		case motionOff:
			k.Jump(b2f(to))
		case motionLite:
			k.Animate(b2f(to), lite)
		default:
			k.Set(b2f(to))
		}
	})
	return k.Get
}

// Keep the queue in view above the chat and give it the space back when folded.
func (a *app) playerRoomChat() {
	t := &a.together
	c := &t.chat
	ink := a.inkOn(true)
	expanded := func() bool { return !c.folded }
	open := a.chatTransition(expanded, motionLand, motionFast)
	menuLine(ink)
	ui.Row().Style(s.Height(36), s.Shrink(0), s.Align(s.Center), s.PaddingX(4), s.Gap(6)).Children(func() {
		ui.ButtonBase().FocusRing(false).Expanded(now(expanded)).Label(now(func() string {
			if c.folded {
				return "展开房间聊天"
			}
			return "收起房间聊天"
		})).Style(s.Align(s.Center), s.Height(32), s.PaddingX(8), s.Gap(7), s.Radius(8),
			s.Hover(s.Background(ink.hover)), s.Pressed(s.Background(ink.press)), turnColors, a.pressTo(0.96), s.TextColor(ink.text)).Children(func() {
			ui.Icon(iconComment).Style(square(15))
			ui.Text(now(func() string { return chatTabLabel(c.unread) })).Style(s.FontSize(14), s.FontWeight(600))
			ui.Icon(iconDown).Style(square(14), s.TextColor(ink.muted), s.Rotate(func() float32 { return 180 * (1 - open()) }))
		}).OnClick(func() { c.folded = !c.folded })
		ui.Text(now(func() string {
			return fmt.Sprintf("%d 人在线", max(t.mroom.OnlineCount, 1))
		})).Style(s.FontSize(12), s.TextColor(ink.muted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		by(func() string { return multiSongKey(t.mcur) }, func(string) {
			if t.mcur.Song != "" {
				a.roomLikeButton(ink)
			}
		})
	})
	shown := func() bool { return !t.open && a.roomChatVisible() }
	follow(shown, func(on, _ bool) {
		if on {
			if c.unread != 0 {
				c.unread = 0
				a.redraw()
			}
			a.refreshRoomHistory(time.Now())
		}
	})
	// The queue grows by 1. Give chat open/2 of the free height, from
	// none to half, and scale both limits with it. Keep the same list if
	// the fold reverses, but stop taking input the moment it closes.
	when(func() bool { return expanded() || open() > growGone }, func() {
		body := ui.Column().Style(s.Basis(0), s.Grow(func() float32 { return open() / (2 - open()) }),
			s.MinHeight(func() float32 { return 156 * open() }), s.MaxHeight(func() float32 { return 330 * open() }),
			s.Overflow(s.ClipY), ui.LiveOpacity(func() float32 { return easeRange(open(), 0.32, 1) }))
		body.IgnoreInput(now(func() bool { return !shown() })).Children(func() { a.roomChatBody(ink, shown, 10) })
	})
}

// Pop on confirmation for this song only. A song coming into view may
// already have the listener's vote.
func (a *app) roomLikeButton(ink paneInk) {
	t := &a.together
	liked := now(func() bool { return a.togetherMultiLiked(t.mcur) })
	const size float32 = 16
	b := roundButton(size, ink.text, "给房间当前歌曲点赞").DimDisabled(false).
		Style(s.When(liked, s.TextColor(pal.accent))).
		Disabled(now(func() bool { return t.busy != "" || liked() })).OnClick(a.togetherMultiLikeSong)
	pose, pop := likePop(b, just(size), just(pal.accent))
	if !ui.Untrack(liked) {
		ui.Watch(liked, func(on, _ bool) {
			if on && a.motion == motionFull {
				pop(true)
			}
		})
	}
	b.Children(func() {
		ui.Icon(func() *ui.SVG {
			if liked() {
				return iconThumbFill
			}
			return iconThumb
		}).Style(square(size), pose)
	})
}

func (a *app) roomChatView(ink paneInk) {
	ui.Column().Style(s.Height(a.roomBodyHeight), s.MinHeight(0)).Children(func() {
		a.roomChatBody(ink, func() bool { return a.together.open }, 20)
	})
}

func (a *app) roomChatBody(ink paneInk, shown func() bool, pad float32) {
	c := &a.together.chat
	// Empty UIDs are reserved for the history action and empty-state row.
	entries := ui.NewMemoFunc(now(func() []music.MultiChatMessage {
		if len(c.messages) == 0 {
			return []music.MultiChatMessage{{}}
		}
		if c.cursor != "" {
			return append([]music.MultiChatMessage{{Time: -1}}, c.messages...)
		}
		return c.messages
	}), slices.Equal[[]music.MultiChatMessage])
	const actionHeight, gap = 32, 12
	list := ui.List(entries, messageKey, func(m music.MultiChatMessage, _ ui.ListRow) {
		switch {
		case m.Time < 0:
			ui.Row().Style(s.Height(actionHeight), s.Justify(s.Center), s.Shrink(0)).Children(func() {
				settingAction(ink, ink.muted, func() string {
					if c.olderFailed {
						return "重试加载更早消息"
					}
					return "加载更早消息"
				}, nil, false, false).OnClick(func() { a.roomHistory(true) })
			})
		case m.UID == "":
			ui.Text(now(func() string {
				if c.loaded {
					return "暂无动态和消息"
				}
				if c.failures > 0 {
					return "暂时无法加载，稍后自动重试"
				}
				return "正在加载…"
			})).Style(s.FontSize(13), s.TextColor(ink.muted), s.TextAlign(s.Center), s.Margin(24, 0, 0, 0))
		default:
			if m.Type == 3 {
				ui.Text(m.Text).Style(s.Shrink(0), s.FontSize(12), s.TextColor(ink.muted), s.TextAlign(s.Center))
				return
			}
			ui.Row().Style(s.Shrink(0), s.Gap(10)).Children(func() {
				a.avatar(now(func() string {
					if a.profile != nil && a.profile.ID == m.UID {
						return a.myImage()
					}
					if img := a.together.musers[m.UID].ImageURL; img != "" {
						return img
					}
					return m.ImageURL
				}), 28, ink.hover)
				ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Text(now(func() string {
							if name := a.togetherMultiUserName(m.UID); name != "" {
								return name
							}
							if m.Name != "" {
								return m.Name
							}
							return "听众 " + m.UID
						})).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(ink.muted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
						ui.Text(time.UnixMilli(m.Time).Format("15:04")).Style(s.FontSize(11), s.TextColor(ink.faint), s.Shrink(0))
					})
					ui.Text(m.Text).Style(s.FontSize(13), s.TextColor(ink.text))
				})
			})
		}
	}).Label("房间消息").Style(s.Grow(1), s.MinHeight(0), s.Padding(4, pad, 10, pad), s.Gap(gap)).FollowEnd()
	when(a.roomChatWritable, func() { a.roomChatComposer(ink, pad, shown) })
	// At offset zero the list normally pins the history button. When a page
	// arrives, keep the former first message in view instead of that button.
	prepend := false
	ui.Watch(func() roomMessageKey {
		rows := entries.Get()
		if rows[0].Time < 0 {
			return messageKey(rows[1])
		}
		return messageKey(rows[0])
	}, func(key, old roomMessageKey) {
		if old.uid == "" || key.time >= old.time {
			return
		}
		if first, _ := list.Visible(); first != 0 {
			return
		}
		for i, row := range entries.Get() {
			if messageKey(row) == old {
				list.ScrollTo(i, s.Start)
				prepend = true
				break
			}
		}
	})
	// A write can complete before history catches up. Scrolling to the
	// previous last row just then can pin it across the next layout. Let
	// FollowEnd work and only correct the position after the new rows fit.
	bottom := true
	ui.Watch(func() roomMessageKey {
		rows := entries.Get()
		return messageKey(rows[len(rows)-1])
	}, func(_, _ roomMessageKey) {
		if list.AtEnd() && shown() {
			bottom = true
		}
	})
	follow(func() int { return c.sent }, func(n, prev int) {
		if n > prev && shown() {
			bottom = true
		}
	})
	// Reopening during the closing animation can reuse this same list.
	follow(shown, func(open, _ bool) { bottom = open })
	ui.AfterFrame(func() {
		if prepend && !bottom {
			// ScrollTo takes effect at layout. Restore the space the action occupied.
			list.ScrollBy(-actionHeight - gap)
		}
		prepend = false
		if bottom && shown() {
			bottom = false
			if !list.AtEnd() {
				list.ScrollToEnd()
			}
		}
	})
}

func (a *app) roomChatComposer(ink paneInk, pad float32, shown func() bool) {
	c := &a.together.chat
	send := func() {
		if shown() {
			a.sendRoomMessage()
		}
	}
	ui.Row().Style(s.Shrink(0), s.Align(s.Center), s.Gap(8), s.Margin(4, pad, 8, pad)).Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(36), s.PaddingX(14), s.Gap(6),
			s.Radius(999), s.Align(s.Center), s.Background(ink.hover)).Children(func() {
			input := ui.TextInputBase(a.typed(func() *string { return &c.draft })).Placeholder("和大家聊聊")
			input.OnSubmit(send)
			input.Label("输入房间消息").Style(s.Grow(1), s.MinWidth(0), s.FontSize(13.5), s.TextColor(ink.text))
			n := now(func() int { return utf8.RuneCountInString(strings.TrimSpace(c.draft)) })
			ui.Show(func() bool { return n() >= roomMessageLimit-10 }, func() {
				ui.Text(func() string { return fmt.Sprintf("%d/%d", n(), roomMessageLimit) }).
					Style(s.FontSize(11), s.Shrink(0), s.FontFeatures("tnum"), s.TextColor(func() s.Color {
						if n() > roomMessageLimit {
							return dangerColor
						}
						return ink.muted
					}))
			})
		})
		a.roomSendButton(shown, send)
	})
}

// Keep the draft and the hit target still as the label gives way to the
// progress indicator. The button stays lit while the room answers.
func (a *app) roomSendButton(shown func() bool, send func()) {
	pending := now(func() bool { return shown() && a.together.chat.sending != nil })
	ready := now(func() bool { return shown() && a.roomMessageReady() })
	lit := a.chatTransition(func() bool { return pending() || ready() }, motionFast, motionHover)
	busy := a.chatTransition(pending, motionFast, motionHover)
	button := fillButtonBase(pal.accent, pal.onAccent).Label("发送").KeepFocus().Busy(pending).DimDisabled(false).
		Disabled(func() bool { return !ready() }).OnClick(send).
		Style(s.Width(64), centered, ui.LiveOpacity(func() float32 { return 0.45 + 0.55*lit() }))
	button.Children(func() {
		ui.Text("发送").Style(s.FontSize(13.5), s.FontWeight(s.Semibold), s.SingleLine(true),
			s.TextAlign(s.Center), s.Y(-1), ui.LiveOpacity(func() float32 { return 1 - easeRange(busy(), 0, 0.6) }))
		ui.Show(func() bool { return busy() > 0 }, func() {
			ui.Row().Style(fills, centered, ui.LiveOpacity(func() float32 { return easeRange(busy(), 0.4, 1) })).
				Children(a.roomSendProgress)
		})
	})
}

// A single round-ended arc turns while the button is waiting. Only the
// indicator repaints, and it comes off the frame clock with the reply.
func (a *app) roomSendProgress() {
	const period = 900 * time.Millisecond
	start, ink := ui.Current().Now(), pal.onAccent
	ui.Box().Role(ui.RoleProgress).Style(square(16)).Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		ring := (&ui.Path{}).Circle(cx, cy, r.W/2-1)
		p.StrokePath(ring, 2, ink.Alpha(0.24))
		var turn float32
		if a.motion != motionOff && !p.ReduceMotion() {
			turn = 360 * float32(p.Now().Sub(start)%period) / float32(period)
			p.AnimationFrame()
		}
		p.Transform(ui.Rotation(turn).Around(cx, cy), func() {
			p.StrokePath(ring.Trim(0, 0.7), 2, ink)
		})
	})
}
