package app

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Hovering the floating glass player bar's progress scrubber shows the same
// round knob as Now Playing rather than the wide capsule pill.
func TestPlayerBarHoverKnobIsRound(t *testing.T) {
	frames := os.Getenv("NM_FRAMES")
	for _, tc := range []struct {
		name   string
		dark   bool
		liquid bool
	}{
		{name: "light-liquid", dark: false, liquid: true},
		{name: "dark-liquid", dark: true, liquid: true},
		{name: "light-plain", dark: false, liquid: false},
		{name: "dark-plain", dark: true, liquid: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := playerBarLayoutApp()
			a.settings.LiquidGlass = tc.liquid
			tt := ui.NewTester(a.view, 1280, 780)
			defer tt.Close()
			tt.SetDark(tc.dark)
			tt.SetPreferences(ui.Preferences{ReduceMotion: false})
			for range 6 {
				tt.Advance(50 * time.Millisecond)
				tt.Frame()
			}

			r := barElement(t, tt, "播放进度")
			if a.barScrub.lens {
				t.Fatal("player bar scrubber enabled capsule lens; want round knob")
			}

			before := tt.Image()
			tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
			for range 25 {
				tt.Advance(20 * time.Millisecond)
				tt.Frame()
			}
			after := tt.Image()

			// Measure the vertical-vs-horizontal span of the changed knob
			// around the playhead (ignoring the thickened track outside it).
			frac := float32(a.pl.Position().Seconds() / a.pl.Duration().Seconds())
			headX := int(r.X + r.W*frac)
			midY := int(r.Y + r.H/2)
			minX, maxX, minY, maxY := headX, headX, midY, midY
			found := false
			for y := max(0, midY-14); y <= min(after.Bounds().Max.Y-1, midY+14); y++ {
				// Skip the central track band (±4px) so we measure the knob's
				// own round cap above and below the bar.
				if y >= midY-4 && y <= midY+4 {
					continue
				}
				for x := max(0, headX-24); x <= min(after.Bounds().Max.X-1, headX+24); x++ {
					p0, p1 := before.RGBAAt(x, y), after.RGBAAt(x, y)
					dr := int(p1.R) - int(p0.R)
					dg := int(p1.G) - int(p0.G)
					db := int(p1.B) - int(p0.B)
					if dr*dr+dg*dg+db*db > 30*30 {
						if !found {
							minX, maxX, minY, maxY = x, x, y, y
							found = true
						} else {
							minX = min(minX, x)
							maxX = max(maxX, x)
							minY = min(minY, y)
							maxY = max(maxY, y)
						}
					}
				}
			}
			if !found {
				t.Fatal("hovering the player bar scrubber did not paint a visible knob")
			}
			kw := maxX - minX + 1
			kh := maxY - minY + 1
			// A 12px round knob has kw <= 18 and kw ≈ kh; the old 30×18 pill
			// exceeded 26px wide with kw > kh+6.
			if kw > 20 || kw > kh+5 {
				t.Fatalf("hovered knob bounds look elongated, not round: width=%d height=%d", kw, kh)
			}

			if frames != "" {
				if err := os.MkdirAll(frames, 0o755); err != nil {
					t.Fatal(err)
				}
				crop := after.SubImage(image.Rect(int(r.X)-60, int(r.Y)-44, int(r.X+r.W)+60, after.Bounds().Max.Y))
				f, err := os.Create(filepath.Join(frames, "bar-knob-"+tc.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, crop); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
