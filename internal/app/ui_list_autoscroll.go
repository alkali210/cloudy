package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Middle-click auto-scroll for virtualized song lists (playlists, search
// results, albums, artist tracks, etc.): middle-clicking anchors an origin
// badge and scrolls continuously as the pointer moves above or below it.
// Supports both click-to-toggle (release within deadzone) and press-and-hold
// (drag beyond deadzone and release). Any subsequent click, Esc, or wheel
// exits cleanly without triggering the underlying row.

const (
	autoScrollDeadzone = 14   // DIPs above/below origin with zero scroll speed
	autoScrollMaxSpeed = 4800 // DIPs/s cap for very long playlists
	autoScrollBadge    = 32   // diameter of the origin indicator circle
)

// autoScrollSpeed returns the vertical scroll speed in DIPs per second for a
// pointer offset dy = pointer.Y - origin.Y. Positive scrolls downward.
func autoScrollSpeed(dy float32) float32 {
	sign := float32(1)
	dist := dy
	if dist < 0 {
		sign, dist = -1, -dist
	}
	dist -= autoScrollDeadzone
	if dist <= 0 {
		return 0
	}
	speed := dist*3.5 + dist*dist*0.045
	if speed > autoScrollMaxSpeed {
		speed = autoScrollMaxSpeed
	}
	return sign * speed
}

// autoScrollDir returns -1 (up), 0 (within deadzone), or 1 (down).
func autoScrollDir(dy float32) int {
	switch {
	case dy < -autoScrollDeadzone:
		return -1
	case dy > autoScrollDeadzone:
		return 1
	default:
		return 0
	}
}

type listAutoScroll struct {
	l       *trackList
	active  *ui.Signal[bool]
	dir     *ui.Signal[int]
	origin  ui.Point
	pointer ui.Point
	held    bool // initial middle button is still down
	dragged bool // pointer moved out of deadzone while held
	loop    *ui.FrameLoop
}

// setupAutoScroll wires middle-click continuous scrolling onto l.
func (l *trackList) setupAutoScroll() {
	a := l.a
	as := &listAutoScroll{
		l:      l,
		active: ui.NewSignal(false),
		dir:    ui.NewSignal(0),
	}
	l.auto = as
	as.loop = ui.OnFrame(func(f ui.Frame) bool {
		if !as.active.Peek() {
			return false
		}
		if a.nowPlaying || a.settingsView.open || a.menu.open || a.songDrag.moving() {
			as.stop()
			return false
		}
		if speed := autoScrollSpeed(as.pointer.Y - as.origin.Y); speed != 0 {
			dt := float32(min(f.Delta.Seconds(), 0.05))
			if dt > 0 {
				l.list.ScrollBy(speed * dt)
			}
		}
		return true
	})

	a.trackAutoScroll = as
	ui.OnCleanup(func() {
		as.stop()
		if a.trackAutoScroll == as {
			a.trackAutoScroll = nil
		}
	})

	// Capture pointer moves, clicks, wheel, and Esc across the whole window
	// while auto-scroll is active so hovering does not highlight rows beneath
	// and clicking to exit never plays a song or opens a menu.
	when(as.active.Get, func() {
		ui.Overlay(func() {
			ink := a.inkOn(false)
			box := ui.Box().Label("自动滚动层").Style(fills, s.Cursor(func() s.CursorShape {
				switch as.dir.Get() {
				case -1:
					return s.CursorResizeN
				case 1:
					return s.CursorResizeS
				default:
					return s.CursorResizeNS
				}
			}))
			box.OnPointerMove(func(x, y float32) {
				as.move(ui.Point{X: x, Y: y})
			}).OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress {
					as.stop()
				}
			}).OnScroll(func(ui.ScrollEvent) bool {
				as.stop()
				return false
			}).OverlayShortcut(0, ui.KeyEscape, as.stop)

			badge := ui.Column().PassThrough(true).Label("自动滚动锚点")
			a.pane(badge, 20, false).Style(
				s.Position(s.Absolute),
				s.Left(as.origin.X-autoScrollBadge/2),
				s.Top(as.origin.Y-autoScrollBadge/2),
				square(autoScrollBadge),
				centered,
				s.Gap(1),
				s.Radius(999),
				s.Shadow(s.BoxShadow{Y: 3, Blur: 12, Spread: -3, Color: s.RGBA(0, 0, 0, 0.28)}),
			)
			if a.motion != motionOff {
				badge.Style(
					s.Enter(s.Opacity(0), s.Scale(0.7)),
					s.Exit(s.Opacity(0), s.Scale(0.7)),
					ui.Animate(&ui.Transition{Animation: motionFast, Opacity: true, Pose: true}),
				)
			}
			badge.Children(func() {
				ui.Icon(iconUp).Style(square(10), s.TextColor(func() s.Color {
					if as.dir.Get() < 0 {
						return a.pal.accent
					}
					return ink.muted
				}))
				ui.Box().Style(square(4), s.Radius(999), s.Background(func() s.Color {
					if as.dir.Get() == 0 {
						return ink.text
					}
					return ink.faint
				}))
				ui.Icon(iconDown).Style(square(10), s.TextColor(func() s.Color {
					if as.dir.Get() > 0 {
						return a.pal.accent
					}
					return ink.muted
				}))
			})
		})
	})
}

// autoScrollOn attaches middle-click auto-scroll handling to an element inside
// the song list without interfering with primary/secondary button handlers.
func (l *trackList) autoScrollOn(el ui.Element) {
	if l.auto == nil {
		return
	}
	el.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button == 2 {
			l.auto.onMiddle(ev)
		}
	})
}

func (as *listAutoScroll) onMiddle(ev ui.PointerEvent) {
	if ev.Button != 2 {
		return
	}
	switch ev.Kind {
	case ui.PointerPress:
		if as.active.Peek() {
			as.stop()
			return
		}
		a := as.l.a
		if a.nowPlaying || a.settingsView.open || a.menu.open || a.songDrag.moving() {
			return
		}
		if a.pageScroll.MaxY() <= 0.5 {
			return
		}
		as.origin = ev.Window
		as.pointer = ev.Window
		as.held = true
		as.dragged = false
		as.dir.Set(0)
		as.active.Set(true)
		as.loop.Start()
	case ui.PointerMove:
		if as.held && as.active.Peek() {
			as.move(ev.Window)
		}
	case ui.PointerRelease:
		if !as.held {
			return
		}
		as.held = false
		if as.dragged {
			as.stop()
		}
	case ui.PointerCancel:
		if as.held {
			as.stop()
		}
	}
}

func (as *listAutoScroll) move(p ui.Point) {
	as.pointer = p
	d := autoScrollDir(p.Y - as.origin.Y)
	if as.held && d != 0 {
		as.dragged = true
	}
	if as.dir.Peek() != d {
		as.dir.Set(d)
	}
}

func (as *listAutoScroll) stop() {
	as.held = false
	as.dragged = false
	as.dir.Set(0)
	if as.active.Peek() {
		as.active.Set(false)
	}
}
