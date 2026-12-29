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

// Middle-clicking artist or album links in a song row starts auto-scroll
// without navigating away, while left-clicking them still opens their pages.
func TestListAutoScrollOnArtistAndAlbumLinks(t *testing.T) {
	tracks := makeTracks(120)
	for i := range tracks {
		tracks[i].Artists = []music.Artist{{ID: "501", Name: "测试歌手"}}
		tracks[i].Album = music.Album{ID: "601", Name: "测试专辑"}
	}
	a := editTestApp()
	a.playlists[neteaseRef(10)].Tracks = tracks
	tt := ui.NewTester(a.view, 1200, 800)
	for range 4 {
		tt.Advance(time.Second / 2)
		tt.Frame()
	}

	for _, label := range []string{"测试歌手", "测试专辑"} {
		box, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing link %q", label)
		}
		middleClickAt(tt, box.Center())
		if a.route.page != pagePlaylist {
			t.Fatalf("middle-clicking %q navigated away to page %v", label, a.route.page)
		}
		if _, ok := tt.Find("自动滚动锚点"); !ok {
			t.Fatalf("middle-clicking %q did not activate auto-scroll", label)
		}
		tt.Key(0, ui.KeyEscape)
		for range 12 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}

	// Normal left-click on artist link still navigates to the artist page.
	if err := tt.Click("测试歌手"); err != nil {
		t.Fatal(err)
	}
	if a.route.page != pageArtist || a.route.ref != neteaseRef(501) {
		t.Fatalf("left-clicking artist link went to %+v, want artist 501", a.route)
	}
}

// Middle-clicking a hovered song row's like button or action buttons starts
// auto-scroll instead of being swallowed by the inner buttons.
func TestListAutoScrollOnRowButtonsAndHeart(t *testing.T) {
	tracks := makeTracks(120)
	a := editTestApp()
	a.playlists[neteaseRef(10)].Tracks = tracks
	tt := ui.NewTester(a.view, 1200, 800)
	for range 4 {
		tt.Advance(time.Second / 2)
		tt.Frame()
	}
	row, ok := tt.Find("曲目 02")
	if !ok {
		t.Fatal("missing track row")
	}
	// Hover the row so the heart and row action buttons appear.
	tt.MoveTo(row.Center())
	for range 6 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}

	for _, label := range []string{"喜欢", "添加到歌单", "查看评论"} {
		btn, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing hovered row button %q", label)
		}
		if btn.Y < row.Y || btn.Y+btn.H > row.Y+row.H+2 {
			t.Fatalf("found %q outside hovered row: btn=%+v row=%+v", label, btn, row)
		}
		middleClickAt(tt, btn.Center())
		if _, ok := tt.Find("自动滚动锚点"); !ok {
			t.Fatalf("middle-clicking %q did not activate auto-scroll", label)
		}
		tt.Key(0, ui.KeyEscape)
		for range 12 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
		tt.MoveTo(row.Center())
		for range 6 {
			tt.Advance(16 * time.Millisecond)
			tt.Frame()
		}
	}
}

// Wheeling while the pointer stays directly over the auto-scroll anchor badge
// exits auto-scroll, and resting in the deadzone or at a scroll boundary stops
// requesting animation frames until the pointer moves or the list grows.
func TestListAutoScrollWheelOnBadgeAndIdleFrameBudget(t *testing.T) {
	a := editTestApp()
	a.playlists[neteaseRef(10)].Tracks = makeTracks(40)
	a.motion = motionOff
	tt := ui.NewTester(a.view, 1200, 800)
	for range 4 {
		tt.Advance(time.Second / 2)
		tt.Frame()
	}
	row, ok := tt.Find("曲目 02")
	if !ok {
		t.Fatal("missing track row")
	}
	origin := row.Center()
	middleClickAt(tt, origin)
	if _, ok := tt.Find("自动滚动锚点"); !ok {
		t.Fatal("auto-scroll did not activate")
	}

	// Resting inside the deadzone must settle to zero pending frames once
	// unrelated row hover transitions finish.
	tt.Advance(time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("auto-scroll kept requesting frames while idle inside deadzone")
	}

	// Wheel right on top of the badge origin must dismiss auto-scroll.
	tt.Scroll(origin, 0, -40)
	tt.Frame()
	if _, still := tt.Find("自动滚动锚点"); still {
		t.Fatal("wheeling on top of anchor badge did not exit auto-scroll")
	}

	// Re-activate, scroll all the way to the bottom boundary, and confirm
	// frames stop once the boundary is reached, then resume if the list grows.
	middleClickAt(tt, origin)
	tt.MoveTo(ui.Point{X: origin.X, Y: origin.Y + 300})
	for range 120 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if a.pageScroll.Y() >= a.pageScroll.MaxY()-0.5 {
			break
		}
	}
	// Let overlay scrollbar flash finish so only auto-scroll could keep frames alive.
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("auto-scroll kept requesting frames after hitting bottom boundary")
	}
	bottomY := a.pageScroll.Y()
	if bottomY < a.pageScroll.MaxY()-1 {
		t.Fatalf("did not reach bottom boundary: y=%v max=%v", bottomY, a.pageScroll.MaxY())
	}

	// Growing the list while still pointing downward resumes scrolling.
	a.playlists[neteaseRef(10)].Tracks = makeTracks(120)
	a.redraw()
	tt.Frame()
	for range 10 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if a.pageScroll.Y() <= bottomY+10 {
		t.Fatalf("auto-scroll did not resume after list grew: y=%v vs old bottom=%v", a.pageScroll.Y(), bottomY)
	}
}
