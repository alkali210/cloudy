package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/drive"
	"github.com/egoist/mygo/ui"
)

// Choosing a global frame rate limit in Appearance settings updates settings,
// applies the cap to drive immediately, and saves/reloads cleanly (clamping
// negative JSON values back to unlimited).
func TestSettingsMaxFPSChoiceAppliesAndPersists(t *testing.T) {
	defer drive.SetMaxFrameRate(0)
	drive.SetMaxFrameRate(0)

	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")

	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.path = path
	a.settingsView.open = true
	a.settingsView.tab = settingsAppearance

	tt := ui.NewTester(a.view, 1200, 820)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Advance(time.Second)
	tt.Frame()

	// Scroll down to 动效与省电 so 帧率限制 is visible and clickable.
	r, ok := tt.Find("帧率限制")
	if !ok {
		t.Fatal("帧率限制 control not found in Appearance settings")
	}
	if r.Y+r.H > 780 {
		a.settingsView.scroll[settingsAppearance].ScrollTo(0, r.Y-300)
		a.redraw()
		tt.Frame()
	}
	if err := tt.Click("帧率限制"); err != nil {
		t.Fatalf("clicking 帧率限制: %v", err)
	}
	tt.Frame()
	if err := tt.Click("60 FPS"); err != nil {
		t.Fatalf("choosing 60 FPS: %v", err)
	}
	tt.Frame()

	if a.settings.MaxFPS != 60 {
		t.Fatalf("settings.MaxFPS = %d, want 60", a.settings.MaxFPS)
	}
	if got := drive.MaxFrameRate(); got != 60 {
		t.Fatalf("drive.MaxFrameRate() = %d, want 60", got)
	}
	loaded, err := readSettings(path, path)
	if err != nil {
		t.Fatalf("readSettings: %v", err)
	}
	if loaded.MaxFPS != 60 {
		t.Fatalf("persisted MaxFPS = %d, want 60", loaded.MaxFPS)
	}

	// Switch back to 不限制.
	if err := tt.Click("帧率限制"); err != nil {
		t.Fatalf("reopening 帧率限制: %v", err)
	}
	tt.Frame()
	if err := tt.Click("不限制"); err != nil {
		t.Fatalf("choosing 不限制: %v", err)
	}
	tt.Frame()
	if a.settings.MaxFPS != 0 || drive.MaxFrameRate() != 0 {
		t.Fatalf("clearing cap failed: settings=%d drive=%d", a.settings.MaxFPS, drive.MaxFrameRate())
	}

	// Negative JSON values normalize to 0 (unlimited).
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"maxFPS": -30}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bad, err := readSettings(badPath, badPath)
	if err != nil {
		t.Fatalf("readSettings(bad): %v", err)
	}
	if bad.MaxFPS != 0 {
		t.Fatalf("negative MaxFPS normalized to %d, want 0", bad.MaxFPS)
	}
}

// Steady 30 FPS frames under a 30 FPS global cap must not be judged janky by
// the performance pane even when system GPU usage is high, and perfReport
// records the active cap.
func TestPerfMeterRespectsMaxFPSCap(t *testing.T) {
	defer drive.SetMaxFrameRate(0)

	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.MaxFPS = 30
	a.perf = &perfLog{}
	m := a.perfOf()
	a.applyMaxFPS()
	m.refresh = 120

	t0 := time.Unix(1000, 0)
	m.from = t0
	for i := range 30 {
		start := t0.Add(time.Duration(i) * (time.Second / 30))
		m.frame(ui.FrameTiming{Start: start, Total: 4 * time.Millisecond, Present: time.Millisecond})
	}
	m.tick(perfSample{at: t0.Add(time.Second), gpu: 95}, ui.GraphicsMemory{}, "", perfJumped{})
	if m.full.verdict != perfSmooth {
		t.Fatalf("capped 30 FPS verdict = %v, want perfSmooth (why=%q)", m.full.verdict, m.full.why)
	}
	if got := a.perfReport(); !strings.Contains(got, "帧率限制（30 FPS）") {
		t.Fatalf("perfReport missing 帧率限制（30 FPS）:\n%s", got)
	}
}

// At 60 FPS on 144 Hz the regular three-refresh gaps used to count as stalls.
func TestPerfMeterCappedRefreshGaps(t *testing.T) {
	m, at := newTestMeter()
	m.refresh, m.capFPS = 144, 60
	for i := range 60 {
		// Round each target to its nearest display refresh.
		tick := (i*144 + 30) / 60
		m.frame(ui.FrameTiming{Start: at.Add(time.Duration(tick) * time.Second / 144), Total: 4 * time.Millisecond})
	}
	m.tick(perfSample{at: at.Add(time.Second), gpu: 95}, ui.GraphicsMemory{}, "", perfJumped{})
	if m.full.verdict != perfSmooth {
		t.Fatalf("normal cadence counted %d slow frames", m.full.slow)
	}
	// Four refreshes per frame really does fall behind the cap.
	for i := range 36 {
		m.frame(ui.FrameTiming{Start: at.Add(time.Second + time.Duration(i)*time.Second/36), Total: 4 * time.Millisecond})
	}
	m.tick(perfSample{at: at.Add(2 * time.Second), gpu: 95}, ui.GraphicsMemory{}, "", perfJumped{})
	if m.full.verdict != perfJanky {
		t.Fatal("missed repeated four-refresh gaps under GPU load")
	}
}
