package app

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func setupSettingsPreviewTester(t *testing.T, dark bool, motion int, glassOff bool) (*app, *ui.Tester) {
	return setupSettingsPreviewTesterSized(t, dark, motion, glassOff, 1060, 760)
}

func setupSettingsPreviewTesterSized(t *testing.T, dark bool, motion int, glassOff bool, w, h float32) (*app, *ui.Tester) {
	t.Helper()
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.Fog = false
	if glassOff {
		a.settings.GlobalGlass = false
		a.settings.GlassPanels = false
		a.settings.MainGlass = false
		a.settings.SidebarGlass = false
		a.settings.LiquidGlass = false
	}
	switch motion {
	case motionOff:
		a.settings.Motion = "off"
	case motionLite:
		a.settings.Motion = "lite"
	default:
		a.settings.Motion = ""
	}
	a.settingsView.open = true
	a.settingsView.tab = settingsNowPlaying
	a.updates = true
	tt := ui.NewTester(a.view, w, h)
	tt.SetDark(dark)
	tt.SetPreferences(ui.Preferences{ReduceMotion: motion == motionOff})
	for range 4 {
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
	}
	tt.Frame()
	if !a.settingsView.preview.placed {
		t.Fatal("settings Now Playing preview was not placed")
	}
	return a, tt
}

func scrollNowPlayingTo(a *app, tt *ui.Tester, y float32) {
	a.settingsView.scroll[settingsNowPlaying].ScrollTo(0, y)
	for range 3 {
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	tt.Frame()
}

// Scrolling 播放页 smoothly morphs the preview from full to compact height when
// motion is on, switches cleanly without intermediate states when motion is off,
// keeps wheel scrolling working over the pinned preview, and asks for no idle frames.
func TestPreviewTransitionMorphsAndHonorsMotion(t *testing.T) {
	a, tt := setupSettingsPreviewTester(t, false, motionFull, false)
	top := a.settingsView.preview.top
	pinY := top + previewHeight - pinnedHeight

	// At rest (y = 0): full preview, unpinned, idle.
	box, ok := tt.Find("播放页预览")
	if !ok {
		t.Fatal("preview element missing at rest")
	}
	if a.previewStuck() || a.previewPinned() || a.previewMorph() != 0 || a.previewDetach() != 0 {
		t.Fatalf("at rest: stuck=%v pinned=%v morph=%.2f detach=%.2f", a.previewStuck(), a.previewPinned(), a.previewMorph(), a.previewDetach())
	}
	if box.H < previewHeight-1 || box.H > previewHeight+1 {
		t.Fatalf("at rest height=%.1f, want %d", box.H, previewHeight)
	}

	// Mid-transition: stuck at top, shrinking continuously between 296 and 184, not yet detached.
	midY := top + (previewHeight-pinnedHeight)/2
	scrollNowPlayingTo(a, tt, midY)
	box, ok = tt.Find("播放页预览")
	if !ok {
		t.Fatal("preview element missing mid-transition")
	}
	if !a.previewStuck() || a.previewPinned() {
		t.Fatalf("mid-transition: stuck=%v pinned=%v, want stuck=true pinned=false", a.previewStuck(), a.previewPinned())
	}
	if m := a.previewMorph(); m < 0.4 || m > 0.6 {
		t.Fatalf("mid-transition morph=%.3f, want ~0.5", m)
	}
	if d := a.previewDetach(); d != 0 {
		t.Fatalf("mid-transition detach=%.3f, want 0 while attached", d)
	}
	wantMidH := float32(previewHeight+pinnedHeight) / 2
	if box.H < wantMidH-2 || box.H > wantMidH+2 {
		t.Fatalf("mid-transition height=%.1f, want ~%.1f", box.H, wantMidH)
	}

	// Just past pin threshold: compact height, partially detached.
	scrollNowPlayingTo(a, tt, pinY+10)
	if !a.previewStuck() || !a.previewPinned() || a.previewMorph() != 1 {
		t.Fatalf("just pinned: stuck=%v pinned=%v morph=%.3f", a.previewStuck(), a.previewPinned(), a.previewMorph())
	}
	if d := a.previewDetach(); d <= 0 || d >= 1 {
		t.Fatalf("just pinned detach=%.3f, want strictly in (0, 1)", d)
	}

	// Further scrolled: fully detached at pinnedHeight.
	scrollNowPlayingTo(a, tt, pinY+80)
	box, ok = tt.Find("播放页预览")
	if !ok {
		t.Fatal("preview element missing when pinned")
	}
	if a.previewMorph() != 1 || a.previewDetach() != 1 {
		t.Fatalf("fully pinned: morph=%.3f detach=%.3f, want 1, 1", a.previewMorph(), a.previewDetach())
	}
	if box.H < pinnedHeight-1 || box.H > pinnedHeight+1 {
		t.Fatalf("pinned height=%.1f, want %d", box.H, pinnedHeight)
	}

	// Wheel scrolling over the pinned preview still scrolls the page both down and up.
	// Use a 560px tall viewport so the page has ample scroll headroom past the pinned threshold.
	aW, ttW := setupSettingsPreviewTesterSized(t, false, motionFull, false, 1060, 560)
	pinYW := aW.settingsView.preview.top + previewHeight - pinnedHeight
	scrollNowPlayingTo(aW, ttW, pinYW+40)
	boxW, ok := ttW.Find("播放页预览")
	if !ok {
		t.Fatal("pinned preview missing for wheel check")
	}
	beforeY := aW.settingsView.scroll[settingsNowPlaying].Y()
	ttW.Scroll(ui.Point{X: boxW.X + boxW.W/2, Y: boxW.Y + boxW.H/2}, 0, 120)
	for range 6 {
		ttW.Advance(50 * time.Millisecond)
		ttW.Frame()
	}
	downY := aW.settingsView.scroll[settingsNowPlaying].Y()
	if downY <= beforeY {
		t.Fatalf("wheel down over pinned preview did not scroll page: before=%.1f after=%.1f", beforeY, downY)
	}
	ttW.Scroll(ui.Point{X: boxW.X + boxW.W/2, Y: boxW.Y + boxW.H/2}, 0, -120)
	for range 6 {
		ttW.Advance(50 * time.Millisecond)
		ttW.Frame()
	}
	if upY := aW.settingsView.scroll[settingsNowPlaying].Y(); upY >= downY {
		t.Fatalf("wheel up over pinned preview did not scroll page: down=%.1f after=%.1f", downY, upY)
	}

	// Once settled with static backdrop, no extra idle frames are requested.
	for range 6 {
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
	}
	if tt.FrameRequested() {
		t.Error("settled pinned preview still requests animation frames")
	}

	// Under motionOff / ReduceMotion, switching is immediate with no intermediate morph.
	aOff, ttOff := setupSettingsPreviewTester(t, false, motionOff, false)
	topOff := aOff.settingsView.preview.top
	pinYOff := topOff + previewHeight - pinnedHeight
	scrollNowPlayingTo(aOff, ttOff, topOff+(previewHeight-pinnedHeight)/2)
	if aOff.previewStuck() || aOff.previewPinned() || aOff.previewMorph() != 0 {
		t.Fatalf("motionOff mid-scroll: stuck=%v pinned=%v morph=%.2f, want false/false/0", aOff.previewStuck(), aOff.previewPinned(), aOff.previewMorph())
	}
	scrollNowPlayingTo(aOff, ttOff, pinYOff+6)
	if !aOff.previewStuck() || !aOff.previewPinned() || aOff.previewMorph() != 1 || aOff.previewDetach() != 1 {
		t.Fatalf("motionOff pinned: stuck=%v pinned=%v morph=%.2f detach=%.2f, want true/true/1/1", aOff.previewStuck(), aOff.previewPinned(), aOff.previewMorph(), aOff.previewDetach())
	}
}

func maxChannelDiff(a, b color.Color) int {
	r0, g0, b0, _ := a.RGBA()
	r1, g1, b1, _ := b.RGBA()
	diff := func(x, y uint32) int {
		if x > y {
			return int((x - y) >> 8)
		}
		return int((y - x) >> 8)
	}
	return max(diff(r0, r1), max(diff(g0, g1), diff(b0, b1)))
}

// The rounded top-left and top-right corners of the preview never show white
// triangular card corners behind them at rest, right after pinning, or when
// lower cards scroll behind the pinned preview (issue #993).
func TestPreviewPinnedHasNoWhiteCornerLeak(t *testing.T) {
	cases := []struct {
		name     string
		dark     bool
		glassOff bool
	}{
		{"light", false, false},
		{"dark", true, false},
		{"light-no-glass", false, true},
		{"dark-no-glass", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Shorter viewport ensures deep-scroll actually moves lower white
			// cards (backdropCards and 效果) directly behind the pinned card's
			// top rounded corners.
			a, tt := setupSettingsPreviewTesterSized(t, tc.dark, motionFull, tc.glassOff, 1060, 520)
			top := a.settingsView.preview.top
			pinY := top + previewHeight - pinnedHeight

			positions := []struct {
				label string
				y     float32
			}{
				{"rest", 0},
				{"mid-morph", top + (previewHeight-pinnedHeight)/2},
				{"just-pinned", pinY + 8},
				{"pinned", pinY + 60},
				{"deep-scroll", pinY + 280},
			}
			for _, pos := range positions {
				scrollNowPlayingTo(a, tt, pos.y)
				box, ok := tt.Find("播放页预览")
				if !ok {
					t.Fatalf("%s: preview missing", pos.label)
				}
				img := tt.Image()
				b := img.Bounds()
				px := func(x, y float32) color.Color {
					ix := min(max(int(x), b.Min.X), b.Max.X-1)
					iy := min(max(int(y), b.Min.Y), b.Max.Y-1)
					return img.At(ix, iy)
				}
				// Compare the pixels in the outer corner cutouts (just outside
				// the radius-20 arc) against the clean settings pane margin
				// immediately outside the card on each side.
				bgLeft := px(box.X-8, box.Y+2)
				cornerLeft := px(box.X+2, box.Y+2)
				if d := maxChannelDiff(bgLeft, cornerLeft); d > 8 {
					t.Errorf("%s: top-left corner leaked card fill (bg=%v corner=%v diff=%d)", pos.label, bgLeft, cornerLeft, d)
				}
				bgRight := px(box.X+box.W+6, box.Y+2)
				cornerRight := px(box.X+box.W-3, box.Y+2)
				if d := maxChannelDiff(bgRight, cornerRight); d > 8 {
					t.Errorf("%s: top-right corner leaked card fill (bg=%v corner=%v diff=%d)", pos.label, bgRight, cornerRight, d)
				}
			}
		})
	}
}

// With NM_FRAMES set, saves light & dark screenshots across the preview
// transition (rest, mid-morph, just-pinned, pinned, deep-scroll) and zoomed
// top-left corner crops for visual inspection.
func TestPreviewTransitionFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	savePNG := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name     string
		dark     bool
		motion   int
		glassOff bool
		h        float32
	}{
		{"light", false, motionFull, false, 760},
		{"dark", true, motionFull, false, 760},
		{"light-noglass", false, motionFull, true, 760},
		{"light-lite", false, motionLite, false, 760},
		{"light-deep", false, motionFull, false, 520},
	} {
		a, tt := setupSettingsPreviewTesterSized(t, tc.dark, tc.motion, tc.glassOff, 1060, tc.h)
		top := a.settingsView.preview.top
		pinY := top + previewHeight - pinnedHeight
		shots := []struct {
			tag string
			y   float32
		}{
			{"0-rest", 0},
			{"1-p25", top + (previewHeight-pinnedHeight)*0.25},
			{"2-p50", top + (previewHeight-pinnedHeight)*0.50},
			{"3-p75", top + (previewHeight-pinnedHeight)*0.75},
			{"4-justpinned", pinY + 8},
			{"5-pinned", pinY + 70},
			{"6-deep", pinY + 260},
		}
		for _, sh := range shots {
			scrollNowPlayingTo(a, tt, sh.y)
			img := tt.Image()
			savePNG(fmt.Sprintf("%s-%s.png", tc.name, sh.tag), img)
		}
	}
}
