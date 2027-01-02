package drive

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/surface"
)

type fakePacerSurface struct {
	platform.Surface
	hz       float64
	requests int
	onReq    func()
}

func (s *fakePacerSurface) RefreshRate() float64 { return s.hz }
func (s *fakePacerSurface) RequestFrame() {
	s.requests++
	if s.onReq != nil {
		s.onReq()
	}
}

type fakeClock struct {
	now   time.Time
	timer *fakeTimer
}

type fakeTimer struct {
	at       time.Time
	fn       func()
	canceled bool
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) After(d time.Duration, fn func()) func() {
	ft := &fakeTimer{at: c.now.Add(d), fn: fn}
	c.timer = ft
	return func() {
		ft.canceled = true
		if c.timer == ft {
			c.timer = nil
		}
	}
}

func (c *fakeClock) fireDue() {
	for c.timer != nil && !c.timer.canceled && !c.timer.at.After(c.now) {
		ft := c.timer
		c.timer = nil
		ft.fn()
	}
}

// Simulates a continuous animation loop (each drawn frame immediately requests
// the next, and a surface tick delivers SurfaceFrame at the display's Hz only
// when a frame was requested) under different display Hz and FPS caps.
func TestFramePacerCapsContinuously(t *testing.T) {
	cases := []struct {
		name         string
		hz           float64
		capFPS       int
		wantMinDraws int
		wantMaxDraws int
	}{
		{name: "unlimited-120hz", hz: 120, capFPS: 0, wantMinDraws: 120, wantMaxDraws: 120},
		{name: "cap60-on-60hz-passthrough", hz: 60, capFPS: 60, wantMinDraws: 60, wantMaxDraws: 60},
		{name: "cap30-on-120hz", hz: 120, capFPS: 30, wantMinDraws: 29, wantMaxDraws: 31},
		{name: "cap60-on-120hz", hz: 120, capFPS: 60, wantMinDraws: 59, wantMaxDraws: 61},
		{name: "cap60-on-144hz", hz: 144, capFPS: 60, wantMinDraws: 59, wantMaxDraws: 61},
		{name: "cap90-on-144hz", hz: 144, capFPS: 90, wantMinDraws: 88, wantMaxDraws: 92},
		{name: "cap30-on-60hz", hz: 60, capFPS: 30, wantMinDraws: 29, wantMaxDraws: 31},
		{name: "cap60-unknown-hz", hz: 0, capFPS: 60, wantMinDraws: 58, wantMaxDraws: 61},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clk := &fakeClock{now: time.Unix(1000, 0)}
			var requested bool
			surf := &fakePacerSurface{
				hz:    tc.hz,
				onReq: func() { requested = true },
			}
			conn := &surface.Conn{
				Surface: surf,
				Post:    func(fn func()) { fn() },
			}
			draws := 0
			p := newFramePacer(conn, func(ev platform.SurfaceEvent) bool {
				if ev.Kind == platform.SurfaceFrame {
					draws++
					// Continuous animation: every frame requests the next.
					surf.RequestFrame()
				}
				return false
			})
			p.fps = func() int { return tc.capFPS }
			p.now = clk.Now
			p.afterFunc = clk.After

			// First frame (initial mount) draws immediately at t=0.
			p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true})
			draws = 0 // measure steady-state frames over the next 1.0s

			simHz := tc.hz
			if simHz <= 0 {
				simHz = 120
			}
			tick := time.Duration(float64(time.Second) / simHz)
			nTicks := int(simHz)
			for i := 1; i <= nTicks; i++ {
				clk.now = time.Unix(1000, 0).Add(time.Duration(i) * tick)
				clk.fireDue()
				if requested {
					requested = false
					p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true})
				}
			}
			if draws < tc.wantMinDraws || draws > tc.wantMaxDraws {
				t.Fatalf("drew %d frames/sec (want %d..%d)", draws, tc.wantMinDraws, tc.wantMaxDraws)
			}
		})
	}
}

// Input, resize, show, first frame, wake-from-idle, and cap removal must never
// wait on a throttle timer; closing/detaching cancels pending wakes cleanly.
func TestFramePacerImmediatePathsAndCleanup(t *testing.T) {
	clk := &fakeClock{now: time.Unix(2000, 0)}
	surf := &fakePacerSurface{hz: 120}
	conn := &surface.Conn{
		Surface: surf,
		Post:    func(fn func()) { fn() },
	}
	var events []platform.SurfaceEventKind
	deferFrame := false
	p := newFramePacer(conn, func(ev platform.SurfaceEvent) bool {
		events = append(events, ev.Kind)
		if ev.Kind == platform.SurfaceFrame && deferFrame {
			return true
		}
		return false
	})
	capVal := 30
	p.fps = func() int { return capVal }
	p.now = clk.Now
	p.afterFunc = clk.After

	// 1. First frame draws immediately.
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true})
	if len(events) != 1 || events[0] != platform.SurfaceFrame {
		t.Fatalf("first frame did not draw immediately: %v", events)
	}

	// 2. Immediate follow-up frame 8ms later is deferred; pointer input still passes immediately.
	clk.now = clk.now.Add(8 * time.Millisecond)
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true})
	if len(events) != 1 || !p.pending {
		t.Fatalf("early frame was not deferred: events=%v pending=%v", events, p.pending)
	}
	p.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: 10, Y: 20})
	if len(events) != 2 || events[1] != platform.PointerMove {
		t.Fatalf("input event did not pass immediately: %v", events)
	}

	// 3. Resize bypasses the pending throttle timer immediately.
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceResize})
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame})
	if len(events) != 4 || events[3] != platform.SurfaceFrame {
		t.Fatalf("resize frame did not draw immediately: %v", events)
	}

	// 4. Changing cap to 0 wakes a deferred window immediately.
	clk.now = clk.now.Add(8 * time.Millisecond)
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true})
	if !p.pending {
		t.Fatal("expected deferred frame before cap removal")
	}
	reqsBefore := surf.requests
	capVal = 0
	p.onCapChanged()
	if p.pending || surf.requests != reqsBefore+1 {
		t.Fatalf("cap removal did not wake deferred frame: pending=%v reqs=%d->%d", p.pending, reqsBefore, surf.requests)
	}

	// 5. Returning true from orig (waitDisplay deferral) does not stamp lastFrame,
	// so the actual GPU-ready frame immediately after draws without waiting another period.
	capVal = 30
	clk.now = clk.now.Add(200 * time.Millisecond) // wake from idle
	deferFrame = true
	if !p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true}) {
		t.Fatal("expected deferred=true from orig")
	}
	deferFrame = false
	clk.now = clk.now.Add(2 * time.Millisecond)
	before := len(events)
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: false})
	if len(events) != before+1 {
		t.Fatalf("frame after waitDisplay deferral was wrongly throttled")
	}

	// 6. Stop cancels any pending timer and prevents RequestFrame after close.
	clk.now = clk.now.Add(8 * time.Millisecond)
	p.event(platform.SurfaceEvent{Kind: platform.SurfaceFrame, Paced: true})
	if !p.pending {
		t.Fatal("expected pending timer before stop")
	}
	reqsBefore = surf.requests
	p.stop()
	clk.now = clk.now.Add(time.Second)
	clk.fireDue()
	if surf.requests != reqsBefore {
		t.Fatalf("stopped pacer still called RequestFrame (%d -> %d)", reqsBefore, surf.requests)
	}
}

// Hiding a window used to lose the only wake for a frame MyGo still expected.
func TestFramePacerResumeAfterHide(t *testing.T) {
	clk := &fakeClock{now: time.Unix(3000, 0)}
	surf := &fakePacerSurface{hz: 120}
	conn := &surface.Conn{Surface: surf, Post: func(fn func()) { fn() }}
	draws := 0
	p := newFramePacer(conn, func(ev platform.SurfaceEvent) bool {
		if ev.Kind == platform.SurfaceFrame {
			draws++
		}
		return false
	})
	p.fps = func() int { return 30 }
	p.now, p.afterFunc = clk.Now, clk.After
	send := func(kind platform.SurfaceEventKind) { p.event(platform.SurfaceEvent{Kind: kind}) }
	send(platform.SurfaceFrame)
	clk.now = clk.now.Add(8 * time.Millisecond)
	send(platform.SurfaceFrame)
	if draws != 1 {
		t.Fatal("expected the second frame to wait")
	}
	send(platform.SurfaceHidden)
	send(platform.SurfaceHidden)
	clk.now = clk.now.Add(time.Second)
	clk.fireDue()
	if surf.requests != 0 {
		t.Fatal("timer woke a hidden window")
	}
	send(platform.SurfaceShown)
	if surf.requests != 1 {
		t.Fatalf("show requested %d frames, want one", surf.requests)
	}
	send(platform.SurfaceFrame)
	if draws != 2 {
		t.Fatal("the deferred frame did not draw on show")
	}
	send(platform.SurfaceHidden)
	send(platform.SurfaceShown)
	if surf.requests != 1 {
		t.Fatal("show woke an idle window")
	}
}
