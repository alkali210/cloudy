package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
)

// autoScrollSpeed stays zero inside the deadzone, grows monotonically with
// distance, is symmetric up/down, and respects the maximum cap.
func TestListAutoScrollSpeed(t *testing.T) {
	for _, dy := range []float32{-autoScrollDeadzone, -5, 0, 5, autoScrollDeadzone} {
		if v := autoScrollSpeed(dy); v != 0 {
			t.Fatalf("deadzone dy=%v gave speed %v, want 0", dy, v)
		}
		if d := autoScrollDir(dy); d != 0 {
			t.Fatalf("deadzone dy=%v gave dir %d, want 0", dy, d)
		}
	}
	prev := float32(0)
	for _, dy := range []float32{20, 50, 120, 260} {
		v := autoScrollSpeed(dy)
		if v <= prev {
			t.Fatalf("speed not increasing at dy=%v: %v <= %v", dy, v, prev)
		}
		if autoScrollSpeed(-dy) != -v {
			t.Fatalf("speed not symmetric at dy=%v: %v vs %v", dy, autoScrollSpeed(-dy), -v)
		}
		if autoScrollDir(dy) != 1 || autoScrollDir(-dy) != -1 {
			t.Fatalf("dir wrong at dy=%v", dy)
		}
		prev = v
	}
	if v := autoScrollSpeed(2000); v != autoScrollMaxSpeed {
		t.Fatalf("uncapped speed %v, want %v", v, autoScrollMaxSpeed)
	}
}

func middleClickAt(tt *ui.Tester, p ui.Point) {
	tt.PressButton(p, 2, 1)
	tt.ReleaseButton(p, 2)
}

func makeTracks(n int) []music.Track {
	tracks := make([]music.Track, n)
	for i := range n {
		tracks[i] = fixtureTrack(int64(1000+i), music.Track{
			Name:     fmt.Sprintf("曲目 %02d", i),
			Duration: 200000,
		})
	}
	return tracks
}

// Middle-clicking a song row in a playlist or search results toggles
// continuous scrolling: moving below/above the anchor scrolls smoothly down/up,
// and clicking or pressing Esc stops without playing the row underneath.
func TestListAutoScrollToggle(t *testing.T) {
	for _, kind := range []string{"playlist", "search"} {
		t.Run(kind, func(t *testing.T) {
			tracks := makeTracks(120)
			var a *app
			if kind == "playlist" {
				a = editTestApp()
				a.playlists[neteaseRef(10)].Tracks = tracks
			} else {
				a = newTestApp()
				a.settings = defaultSettings()
				r := route{page: pageSearch, query: "测试", kind: music.SearchTracks}
				a.route = r
				a.searches[r] = &searchData{
					res:  music.SearchResult{Tracks: tracks},
					page: paged{loaded: true},
				}
			}
			tt := ui.NewTester(a.view, 1200, 800)
			for range 4 {
				tt.Advance(time.Second / 2)
				tt.Frame()
			}
			row, ok := tt.Find("曲目 02")
			if !ok {
				t.Fatalf("missing track row in %s", kind)
			}
			origin := ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2}
			middleClickAt(tt, origin)
			if _, ok := tt.Find("自动滚动锚点"); !ok {
				t.Fatal("middle click did not activate auto-scroll anchor")
			}
			if a.pl.Current() != nil {
				t.Fatal("middle click played the song")
			}

			// Staying inside deadzone does not scroll.
			startY := a.pageScroll.Y()
			tt.MoveTo(ui.Point{X: origin.X, Y: origin.Y + 8})
			for range 6 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if a.pageScroll.Y() != startY {
				t.Fatalf("scrolled inside deadzone: %v -> %v", startY, a.pageScroll.Y())
			}

			// Moving below anchor scrolls downward continuously.
			tt.MoveTo(ui.Point{X: origin.X, Y: origin.Y + 140})
			for range 20 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			downY := a.pageScroll.Y()
			if downY <= startY+100 {
				t.Fatalf("did not scroll down: %v -> %v", startY, downY)
			}

			if dir := os.Getenv("NM_FRAMES"); dir != "" && kind == "playlist" {
				os.MkdirAll(dir, 0o755)
				for _, dark := range []bool{false, true} {
					tt.SetDark(dark)
					tt.Frame()
					name := "autoscroll-light.png"
					if dark {
						name = "autoscroll-dark.png"
					}
					f, err := os.Create(filepath.Join(dir, name))
					if err != nil {
						t.Fatal(err)
					}
					png.Encode(f, tt.Image())
					f.Close()
				}
				tt.SetDark(false)
				tt.Frame()
			}

			// Moving above anchor scrolls back upward.
			tt.MoveTo(ui.Point{X: origin.X, Y: origin.Y - 140})
			for range 20 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			upY := a.pageScroll.Y()
			if upY >= downY-50 {
				t.Fatalf("did not scroll back up: %v -> %v", downY, upY)
			}

			// Left-clicking stops auto-scroll without triggering the row beneath.
			tt.ClickAt(ui.Point{X: origin.X, Y: origin.Y + 60})
			for range 12 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if _, still := tt.Find("自动滚动锚点"); still {
				t.Fatal("left click did not dismiss auto-scroll")
			}
			if a.pl.Current() != nil {
				t.Fatal("stopping click accidentally played a song")
			}
			stoppedY := a.pageScroll.Y()
			for range 10 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if a.pageScroll.Y() != stoppedY {
				t.Fatalf("kept scrolling after stop: %v -> %v", stoppedY, a.pageScroll.Y())
			}

			// Pressing Esc also stops toggle auto-scroll.
			middleClickAt(tt, origin)
			if _, ok := tt.Find("自动滚动锚点"); !ok {
				t.Fatal("second middle click did not activate auto-scroll")
			}
			tt.Key(0, ui.KeyEscape)
			for range 12 {
				tt.Advance(16 * time.Millisecond)
				tt.Frame()
			}
			if _, still := tt.Find("自动滚动锚点"); still {
				t.Fatal("Esc did not dismiss auto-scroll")
			}
		})
	}
}

// Pressing middle mouse button, dragging past the deadzone, and releasing
// scrolls while held and stops automatically upon release.
func TestListAutoScrollPressAndHold(t *testing.T) {
	a := editTestApp()
	a.playlists[neteaseRef(10)].Tracks = makeTracks(120)
	tt := ui.NewTester(a.view, 1200, 800)
	for range 4 {
		tt.Advance(time.Second / 2)
		tt.Frame()
	}
	row, ok := tt.Find("曲目 02")
	if !ok {
		t.Fatal("missing track row")
	}
	origin := ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2}
	dragTo := ui.Point{X: origin.X, Y: origin.Y + 80}
	tt.PressButton(origin, 2, 1)
	tt.MoveTo(dragTo)
	for range 10 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if a.pageScroll.Y() <= 10 {
		t.Fatalf("press-and-hold drag did not scroll: y=%v", a.pageScroll.Y())
	}
	tt.ReleaseButton(dragTo, 2)
	for range 12 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if _, still := tt.Find("自动滚动锚点"); still {
		t.Fatal("releasing after press-and-hold drag did not stop auto-scroll")
	}
}

// Middle-clicking a short non-scrollable list does not activate auto-scroll.
func TestListAutoScrollShortListIgnored(t *testing.T) {
	a := editTestApp()
	a.playlists[neteaseRef(10)].Tracks = makeTracks(3)
	tt := ui.NewTester(a.view, 1200, 800)
	for range 4 {
		tt.Advance(time.Second / 2)
		tt.Frame()
	}
	row, ok := tt.Find("曲目 01")
	if !ok {
		t.Fatal("missing track row")
	}
	middleClickAt(tt, ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	if _, ok := tt.Find("自动滚动锚点"); ok {
		t.Fatal("non-scrollable list activated auto-scroll")
	}
}
