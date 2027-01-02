package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/audio"
	"github.com/nya-owo/cloudy/internal/music"
)

// Dragging the progress bar seeks once, where it is let go: not as the
// pointer moves, even off the thin bar, and not to the end, which would
// play the next song, before it is let go.
func TestScrubSeeksOnRelease(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	tr := fixtureTrack(7, music.Track{Name: "宝船", Duration: 200000})
	a.pl.Cue([]music.Track{tr, namedSong(8, "下一首")})
	a.pl.SetLyrics(nil)
	out := audio.NewPlayer(&silence{})
	out.SetVolume(0)
	out.Play()
	a.pl.Attach(out)
	defer out.Close()
	a.nowPlaying = true
	tt := ui.NewTester(a.view, 1200, 800)
	tt.Advance(time.Second)
	tt.Frame()
	// As a screen reader finds it, which leaves out the player bar's, covered.
	found, ok := tt.AccessNamed("播放进度")
	if !ok {
		t.Fatal("no progress bar")
	}
	bar := found.Bounds
	y := bar.Y + bar.H/2
	at := func(f float32) float32 { return bar.X + bar.W*f }

	tt.Press(ui.Point{X: at(0.25), Y: y}, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: at(0.6), Y: y - 40}) // off the bar, above it
	tt.Frame()
	tt.MoveTo(ui.Point{X: at(1) + 30, Y: y + 30}) // past its end, below it
	tt.Frame()
	if pos := a.pl.Position(); pos > 10*time.Second {
		t.Fatalf("seeked to %v while dragging", pos)
	}
	if a.pl.Current().ID != "7" {
		t.Fatal("went to the next song while dragging")
	}
	tt.MoveTo(ui.Point{X: at(0.6), Y: y - 40})
	tt.Frame()
	tt.Release(ui.Point{X: at(0.6), Y: y - 40})
	tt.Frame()
	tt.Frame()
	if pos := a.pl.Position(); pos < 110*time.Second || pos > 130*time.Second {
		t.Errorf("let go at 60%%, at %v", pos)
	}
}

// The progress bar's glide spring approaches its target monotonically from
// either direction with zero overshoot and stays within [0, 1].
func TestScrubFollowArrivesWithoutOvershoot(t *testing.T) {
	for _, omega := range []float32{scrubFullOmega, scrubLiteOmega} {
		// Forward jump.
		x, v := float32(0.1), float32(0)
		prev := x
		for range 120 {
			x, v = scrubFollow(x, v, 0.85, 0, omega, 1.0/120)
			if x < prev-1e-6 || x > 0.85+1e-5 {
				t.Fatalf("omega=%v forward: x=%v prev=%v, want monotonic in [0.1, 0.85]", omega, x, prev)
			}
			prev = x
		}
		if abs32(x-0.85) > 0.001 {
			t.Fatalf("omega=%v forward: after 1s x=%v, want 0.85", omega, x)
		}
		// Backward jump (e.g. track switch back to 0).
		x, v = 0.9, 0
		prev = x
		for range 120 {
			x, v = scrubFollow(x, v, 0, 0, omega, 1.0/120)
			if x > prev+1e-6 || x < 0 {
				t.Fatalf("omega=%v backward: x=%v prev=%v, want monotonic in [0, 0.9]", omega, x, prev)
			}
			prev = x
		}
		if x > 0.001 {
			t.Fatalf("omega=%v backward: after 1s x=%v, want 0", omega, x)
		}
	}
}

// Seeking while a short track is actively playing must converge to the moving
// playhead with zero lag and exit gliding instead of staying stuck at 60fps.
func TestScrubSeekDuringPlaybackSettles(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.BarSpin = false
	a.settings.Smoke = false
	a.motion = motionFull
	a.nowPlaying = true
	a.npPane = paneStage
	a.pl.Cue([]music.Track{fixtureTrack(1, music.Track{Name: "短曲", Duration: 60000})})
	a.pl.SetLyrics(nil)
	a.pl.Hold(2 * time.Second)
	tt := ui.NewTester(a.view, 1000, 700)
	defer tt.Close()
	tt.Frame()

	// Jump forward while playing, then advance playback at real-time speed.
	pos := 20 * time.Second
	a.pl.Hold(pos)
	a.redraw()
	tt.Frame()
	if !a.npScrub.gliding {
		t.Fatal("seek during playback did not start gliding")
	}
	for range 45 {
		pos += 16 * time.Millisecond
		a.pl.Hold(pos)
		a.redraw()
		tt.Frame()
	}
	if a.npScrub.gliding {
		t.Fatalf("scrubber stayed gliding during active playback: shown=%.5f target=%.5f v=%.5f",
			a.npScrub.shown, float32(pos.Seconds()/60), a.npScrub.shownV)
	}
	want := float32(pos.Seconds() / 60)
	if abs32(a.npScrub.shown-want) > 0.002 {
		t.Fatalf("settled shown=%.5f, want %.5f", a.npScrub.shown, want)
	}
}

// Seeking playback glides the displayed playhead smoothly across intermediate
// frames in both the player bar and Now Playing, without overshoot, and stops
// requesting animation frames once settled.
func TestScrubSeekGlidesSmoothlyAndSettles(t *testing.T) {
	for _, tc := range []struct {
		name       string
		nowPlaying bool
		motion     string
	}{
		{name: "bar-full", nowPlaying: false, motion: "full"},
		{name: "bar-lite", nowPlaying: false, motion: "lite"},
		{name: "np-full", nowPlaying: true, motion: "full"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := playerBarLayoutApp()
			a.settings.BarSpin = false
			a.settings.Smoke = false
			a.settings.Motion = tc.motion
			a.nowPlaying = tc.nowPlaying
			a.pl.Seek(25 * time.Second) // ~10% of 249s
			tt := ui.NewTester(a.view, 1280, 780)
			defer tt.Close()
			tt.SetPreferences(ui.Preferences{ReduceMotion: false})
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()

			st := &a.barScrub
			if tc.nowPlaying {
				st = &a.npScrub
			}
			start := st.shown
			want := float32(180.0 / 249.0)
			a.pl.Seek(180 * time.Second)
			a.redraw()
			tt.Frame()

			if !st.gliding {
				t.Fatalf("seek did not start gliding (shown=%v, want=%v)", st.shown, want)
			}
			sawMiddle := false
			prev := start
			for range 60 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
				cur := st.shown
				if cur < prev-1e-5 || cur > want+1e-4 {
					t.Fatalf("non-monotonic or overshoot: cur=%v prev=%v want=%v", cur, prev, want)
				}
				if cur > start+0.05 && cur < want-0.05 {
					sawMiddle = true
				}
				prev = cur
			}
			if !sawMiddle {
				t.Fatalf("glide never painted intermediate positions between %v and %v (ended at %v)", start, want, st.shown)
			}
			if abs32(st.shown-want) > 0.002 || st.gliding {
				t.Fatalf("glide did not settle: shown=%v want=%v gliding=%v", st.shown, want, st.gliding)
			}
			// Paused and settled: must not keep requesting animation frames.
			for range 5 {
				tt.Advance(50 * time.Millisecond)
				if tt.FrameRequested() {
					t.Fatal("settled progress bar kept requesting frames")
				}
			}
		})
	}
}

// With motion turned off or system ReduceMotion enabled, seeking jumps
// immediately with no gliding and no extra animation frames.
func TestScrubMotionOffJumpsDirectly(t *testing.T) {
	for _, tc := range []struct {
		name   string
		motion string
		reduce bool
	}{
		{name: "setting-off", motion: "off", reduce: false},
		{name: "reduce-motion", motion: "full", reduce: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := playerBarLayoutApp()
			a.settings.BarSpin = false
			a.settings.Smoke = false
			a.settings.Motion = tc.motion
			a.pl.Seek(20 * time.Second)
			tt := ui.NewTester(a.view, 1280, 780)
			defer tt.Close()
			tt.SetPreferences(ui.Preferences{ReduceMotion: tc.reduce})
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()

			want := float32(180.0 / 249.0)
			a.pl.Seek(180 * time.Second)
			a.redraw()
			tt.Frame()

			if a.barScrub.gliding || abs32(a.barScrub.shown-want) > 1e-4 {
				t.Fatalf("expected immediate jump to %v, got shown=%v gliding=%v", want, a.barScrub.shown, a.barScrub.gliding)
			}
			tt.Advance(16 * time.Millisecond)
			if tt.FrameRequested() {
				t.Fatal("motionOff progress bar requested extra animation frame")
			}
		})
	}
}

// Dragging the progress bar tracks the pointer immediately with zero lag,
// while a plain click on a new spot glides smoothly to it.
func TestScrubDragTracksDirectly(t *testing.T) {
	a := playerBarLayoutApp()
	a.settings.BarSpin = false
	a.settings.Smoke = false
	a.settings.Motion = "full"
	a.pl.Seek(25 * time.Second) // ~10%
	tt := ui.NewTester(a.view, 1280, 780)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{ReduceMotion: false})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	bar := barElement(t, tt, "播放进度")
	y := bar.Y + bar.H/2
	at := func(f float32) ui.Point { return ui.Point{X: bar.X + bar.W*f, Y: y} }

	// Pure click at 75%: glides smoothly rather than teleporting on the first frame.
	start := a.barScrub.shown
	tt.ClickAt(at(0.75))
	tt.Frame()
	if !a.barScrub.gliding {
		t.Fatalf("plain click did not glide (shown=%v)", a.barScrub.shown)
	}
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if a.barScrub.shown <= start+0.02 || a.barScrub.shown >= 0.72 {
		t.Fatalf("plain click did not interpolate smoothly: start=%v cur=%v", start, a.barScrub.shown)
	}
	// Let the click settle.
	for range 40 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}

	// Active drag from 75% down to 30%: tracks 1:1 immediately without lagging.
	tt.Press(at(0.75), 0)
	tt.Frame()
	tt.MoveTo(at(0.30))
	tt.Frame()
	if !a.barScrub.dragged {
		t.Fatal("dragging the bar did not enter direct drag mode")
	}
	if a.barScrub.gliding || abs32(a.barScrub.shown-0.30) > 0.02 {
		t.Fatalf("active drag lagged behind pointer: shown=%v gliding=%v, want ~0.30", a.barScrub.shown, a.barScrub.gliding)
	}
	tt.MoveTo(at(0.55))
	tt.Frame()
	if abs32(a.barScrub.shown-0.55) > 0.02 {
		t.Fatalf("continued drag lagged behind pointer: shown=%v, want ~0.55", a.barScrub.shown)
	}
	tt.Release(at(0.55))
	tt.Frame()
}

// Switching tracks glides smoothly back to the new track's position, and
// reopening Now Playing after listening elsewhere starts cleanly at the
// current position without gliding from a stale one.
func TestScrubTrackSwitchGlidesAndUnmountsCleanly(t *testing.T) {
	a := playerBarLayoutApp()
	a.settings.BarSpin = false
	a.settings.Smoke = false
	a.settings.Motion = "full"
	q := []music.Track{
		fixtureTrack(7, music.Track{Name: "Song A", Duration: 200000}),
		fixtureTrack(8, music.Track{Name: "Song B", Duration: 200000}),
	}
	a.pl.Cue(q)
	a.pl.Seek(160 * time.Second) // 80%
	tt := ui.NewTester(a.view, 1280, 780)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{ReduceMotion: false})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()

	// Switch to Song B (position 0): glides smoothly back from 80% to 0%.
	a.pl.Next()
	a.redraw()
	tt.Frame()
	if !a.barScrub.gliding {
		t.Fatalf("track switch did not start gliding (shown=%v)", a.barScrub.shown)
	}
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if a.barScrub.shown <= 0.05 || a.barScrub.shown >= 0.78 {
		t.Fatalf("track switch did not pass through intermediate position: shown=%v", a.barScrub.shown)
	}
	for range 40 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if a.barScrub.gliding || a.barScrub.shown > 0.002 {
		t.Fatalf("track switch did not settle at 0: shown=%v gliding=%v", a.barScrub.shown, a.barScrub.gliding)
	}

	// Open Now Playing at 20%, close it, advance playback to 70%, then reopen:
	// npScrub was unmounted so reopening must start at 70%, not glide from 20%.
	a.pl.Seek(40 * time.Second)
	a.nowPlaying = true
	a.redraw()
	for range 30 {
		tt.Advance(30 * time.Millisecond)
		tt.Frame()
	}
	a.nowPlaying = false
	a.redraw()
	for range 30 {
		tt.Advance(30 * time.Millisecond)
		tt.Frame()
	}
	a.pl.Seek(140 * time.Second) // 70%
	a.nowPlaying = true
	a.redraw()
	sawMount := false
	for range 30 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		if a.npScrub.shownOK {
			if a.npScrub.gliding || abs32(a.npScrub.shown-0.70) > 0.01 {
				t.Fatalf("reopened Now Playing had stale scrub state on first paint: shown=%v gliding=%v", a.npScrub.shown, a.npScrub.gliding)
			}
			sawMount = true
			break
		}
	}
	if !sawMount {
		t.Fatal("reopened Now Playing never painted npScrub")
	}
}

// Moving the played capsule across fractional sub-pixels inside a single
// device pixel must smoothly increase the leading pixel's coverage rather than
// stepping once per whole pixel or quarter-pixel.
func TestScrubPlayedAdvancesSubpixelSmoothly(t *testing.T) {
	head := ui.NewSignal(float32(50))
	tt := ui.NewTester(func() {
		el := ui.Box().Style(style.Width(120), style.Height(20)).Draw(drawn(func(p painter, r ui.Rect) {
			track := ui.Rect{X: 10, Y: 8, W: 100, H: 4}
			p.Fill(track, style.RGB(0, 0, 0), 2)
			drawScrubPlayed(p, track, head.Peek(), 4, func(box ui.Rect) {
				p.Fill(box, white, 2)
			})
		}))
		redrawn(el, func() { head.Get() })
	}, 120, 20)
	defer tt.Close()

	// Sample 8 sub-pixel positions across x in [50, 51).
	prev := uint8(0)
	distinct := map[uint8]bool{}
	for i := range 8 {
		head.Set(50 + float32(i)/8)
		tt.Frame()
		c := tt.Image().RGBAAt(50, 10)
		if c.R < prev {
			t.Fatalf("step %d: leading pixel went backwards: %d < %d", i, c.R, prev)
		}
		prev = c.R
		distinct[c.R] = true
	}
	if len(distinct) < 6 {
		t.Fatalf("leading pixel had only %d distinct coverage levels across 8 sub-pixel steps (want >= 6)", len(distinct))
	}
}

// While playback is actively advancing (even with BarSpin off), the scrubber
// requests continuous smooth frames; once playback stalls or holds constant,
// it backs off to the low-rate per-pixel budget.
func TestScrubSmoothCadenceDuringActivePlayback(t *testing.T) {
	a := playerBarLayoutApp()
	a.settings.BarSpin = false
	a.settings.Smoke = false
	a.motion = motionFull
	pos := 30 * time.Second
	a.pl.Hold(pos)
	tt := ui.NewTester(a.view, 1280, 780)
	defer tt.Close()
	tt.Frame()

	// Advance playback continuously for ~480ms: after the initial 60ms probe
	// detects motion, the scrubber should run smoothly at ~60fps rather than
	// waiting for the ~500ms whole-pixel interval.
	for range 4 {
		pos += 16 * time.Millisecond
		a.pl.Hold(pos)
		tt.Advance(16 * time.Millisecond)
	}
	before := tt.Stats().Frames
	for range 30 {
		pos += 16 * time.Millisecond
		a.pl.Hold(pos)
		tt.Advance(16 * time.Millisecond)
	}
	if got := tt.Stats().Frames - before; got < 24 {
		t.Fatalf("during active playback, scrubber painted only %d frames in 480ms (want >= 24)", got)
	}

	// Freeze playback position: after the brief stall window (>250ms), the
	// scrubber backs off to low-rate per-pixel wakeups.
	tt.Advance(time.Second)
	tt.Frame()
	stalled := 0
	for range 60 {
		tt.Advance(time.Second / 60)
		if tt.FrameRequested() {
			stalled++
			tt.Frame()
		}
	}
	if stalled > 3 {
		t.Fatalf("stalled playback asked for %d frames/sec (want <= 3)", stalled)
	}
}
