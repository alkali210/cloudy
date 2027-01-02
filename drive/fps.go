package drive

import (
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/surface"
)

// maxFrameRate is the global frame rate cap across all native windows (0 = unlimited).
var maxFrameRate atomic.Int32

// SetMaxFrameRate sets a global frame rate cap (in frames per second) for all
// native MyGo windows; 0 (or negative) removes the cap so windows follow their
// display's refresh rate. Main thread only.
func SetMaxFrameRate(fps int) {
	if fps < 0 {
		fps = 0
	}
	maxFrameRate.Store(int32(fps))
	for _, c := range contents {
		if c.pacer != nil {
			c.pacer.onCapChanged()
		}
	}
}

// MaxFrameRate returns the current global frame rate cap (0 = unlimited).
func MaxFrameRate() int {
	return int(maxFrameRate.Load())
}

// refreshCacheFor matches MyGo's ui.refreshFor so we don't query the OS for
// monitor refresh rate on every frame while still picking up monitor changes.
const refreshCacheFor = 2 * time.Second

// framePacer wraps a window's surface.Conn.Event to pace SurfaceFrame events
// when a global frame rate cap is active, while keeping input, resizes, first
// frames, and wake-from-idle frames immediate. Main thread only.
type framePacer struct {
	conn *surface.Conn
	orig func(platform.SurfaceEvent) bool

	fps       func() int
	now       func() time.Time
	afterFunc func(time.Duration, func()) func()

	hasFrame  bool
	forceNext bool
	resume    bool // a deferred frame lost its timer while hidden
	closed    bool

	lastFrame time.Time
	nextAt    time.Time

	hz     float64
	hzAt   time.Time
	hzRead bool

	pending  bool
	timerGen uint64
	stopWait func()
}

func newFramePacer(conn *surface.Conn, orig func(platform.SurfaceEvent) bool) *framePacer {
	return &framePacer{
		conn: conn,
		orig: orig,
		fps:  MaxFrameRate,
		now:  time.Now,
		afterFunc: func(d time.Duration, fn func()) func() {
			t := time.AfterFunc(d, fn)
			return func() { t.Stop() }
		},
	}
}

func (p *framePacer) refreshRate(now time.Time) float64 {
	if p.conn == nil || p.conn.Surface == nil {
		return 0
	}
	if !p.hzRead || now.Sub(p.hzAt) > refreshCacheFor {
		p.hz = p.conn.Surface.RefreshRate()
		p.hzAt = now
		p.hzRead = true
	}
	return p.hz
}

func (p *framePacer) cancelTimer() {
	if p.stopWait != nil {
		p.stopWait()
		p.stopWait = nil
	}
	p.pending = false
	p.timerGen++
}

// stop tears down any pending wake timer when the window closes or detaches.
func (p *framePacer) stop() {
	p.closed = true
	p.cancelTimer()
}

// onCapChanged wakes any window that had a deferred frame waiting on a slower cap.
func (p *framePacer) onCapChanged() {
	if p.closed {
		return
	}
	p.nextAt = time.Time{}
	if p.pending {
		p.cancelTimer()
		if p.conn != nil && p.conn.Surface != nil {
			p.conn.Surface.RequestFrame()
		}
	}
}

func (p *framePacer) event(ev platform.SurfaceEvent) bool {
	if ev.Kind != platform.SurfaceFrame {
		switch ev.Kind {
		case platform.SurfaceResize:
			p.forceNext = true
			p.hzRead = false
			p.cancelTimer()
		case platform.SurfaceShown:
			p.forceNext = true
			wake := p.resume || p.pending
			p.resume = false
			p.cancelTimer()
			if wake && !p.closed {
				p.conn.Surface.RequestFrame()
			}
		case platform.SurfaceHidden:
			// MyGo still counts this frame as requested. It never saw
			// the deferred event, so it won't ask again on show.
			p.resume = p.resume || p.pending
			p.cancelTimer()
		}
		return p.orig(ev)
	}

	p.resume = false
	fps := p.fps()
	now := p.now()
	if p.closed || fps <= 0 || !p.hasFrame || p.forceNext {
		p.cancelTimer()
		p.forceNext = false
		deferred := p.orig(ev)
		if !deferred {
			p.hasFrame = true
			p.lastFrame = now
			p.nextAt = time.Time{}
		}
		return deferred
	}

	hz := p.refreshRate(now)
	if hz > 0 && float64(fps) >= hz-0.5 {
		p.cancelTimer()
		deferred := p.orig(ev)
		if !deferred {
			p.hasFrame = true
			p.lastFrame = now
			p.nextAt = time.Time{}
		}
		return deferred
	}

	step := time.Duration(float64(time.Second) / float64(fps))
	// Allow half a display refresh (capped at step/4, or 1ms when display Hz
	// is unknown) so wakes land cleanly on the nearest VSync without bouncing.
	jitter := time.Millisecond
	if hz > 0 {
		jitter = max(jitter, time.Duration(float64(time.Second)/(2*hz)))
	}
	jitter = min(jitter, step/4)

	if p.nextAt.IsZero() {
		p.nextAt = p.lastFrame.Add(step)
	}
	gate := p.nextAt.Add(-jitter)
	if now.Before(gate) {
		p.scheduleWake(gate.Sub(now))
		return false
	}

	p.cancelTimer()
	deferred := p.orig(ev)
	if !deferred {
		p.hasFrame = true
		p.lastFrame = now
		// Phase-locked advance: keeps average FPS exact across non-divisor
		// refresh rates (e.g. 60 FPS on 144 Hz) without catch-up bursts after idle.
		next := p.nextAt.Add(step)
		if !next.After(now) || next.Sub(now) > 2*step {
			next = now.Add(step)
		}
		p.nextAt = next
	}
	return deferred
}

func (p *framePacer) scheduleWake(wait time.Duration) {
	if p.pending || p.closed || p.conn == nil || p.conn.Surface == nil || p.conn.Post == nil {
		return
	}
	p.pending = true
	p.timerGen++
	gen := p.timerGen
	p.stopWait = p.afterFunc(wait, func() {
		p.conn.Post(func() {
			if p.closed || p.timerGen != gen {
				return
			}
			p.pending = false
			p.stopWait = nil
			p.conn.Surface.RequestFrame()
		})
	})
}
