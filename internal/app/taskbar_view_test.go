package app

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
)

// The taskbar lyrics show the song, over the pointer its buttons, and
// follow the songs changing.
func TestTaskbarLyricsView(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.pl.Cue([]music.Track{
		fixtureTrack(7, music.Track{Name: "宝船", Duration: 200000}), fixtureTrack(8, music.Track{Name: "别回头", Duration: 200000}),
	})
	tt := ui.NewTester(a.tbView, tbMaxW, 48)
	defer tt.Close()
	tt.Advance(time.Second)
	if !tt.HasText("宝船") {
		t.Fatalf("does not show the song: %q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "下一首"); ok {
		t.Error("the buttons show with the pointer elsewhere")
	}
	if err := tt.Hover("打开 Cloudy"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click("下一首"); err != nil {
		t.Fatal(err)
	}
	a.tb.live.changed()
	a.redraw()
	tt.Advance(time.Second)
	if !tt.HasText("别回头") || tt.HasText("宝船") {
		t.Errorf("after the next song it shows %q", tt.Texts())
	}
	// A right click opens the app's menu, on a button too.
	opened := 0
	tbRightClick = func(*app) { opened++ }
	t.Cleanup(func() { tbRightClick = (*app).tbMenu })
	for i, on := range []string{"别回头", "下一首"} {
		at, ok := tt.Find(on)
		if !ok {
			t.Fatalf("no %s", on)
		}
		tt.RightClickAt(at.Center())
		if opened != i+1 {
			t.Errorf("a right click on %s did not open the menu", on)
		}
	}
}

// They stay in the taskbar while nothing plays: with the song as it is paused,
// with Cloudy's name as there is none, and their buttons do no harm.
func TestTaskbarLyricsNothingPlays(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	tt := ui.NewTester(a.tbView, tbMaxW, 48)
	defer tt.Close()
	tt.Advance(time.Second)
	if name := mygo.App.Name(); !tt.HasText(name) {
		t.Errorf("with no song it shows %q, want %q", tt.Texts(), name)
	}
	if err := tt.Hover("打开 Cloudy"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	for _, on := range []string{"上一首", "下一首"} {
		if err := tt.Click(on); err != nil {
			t.Error(err)
		}
	}
	a.pl.Cue([]music.Track{fixtureTrack(7, music.Track{Name: "宝船", Duration: 200000})})
	a.tb.live.changed()
	a.redraw()
	tt.Advance(time.Second)
	if a.pl.Playing() || !tt.HasText("宝船") {
		t.Errorf("paused it shows %q", tt.Texts())
	}
}

// Repeated cover clicks minimize and restore Cloudy, but switching away first
// makes the next click bring the main window forward again.
func TestTaskbarLyricsCoverToggle(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	open, minimize, foreground := tbOpen, tbMinimize, tbForeground
	t.Cleanup(func() { tbOpen, tbMinimize, tbForeground = open, minimize, foreground })
	active := false
	opened, minimized := 0, 0
	tbForeground = func(*app) bool { return active }
	tbOpen = func(*app) {
		active = true
		opened++
	}
	tbMinimize = func(*app) {
		active = false
		minimized++
	}
	tt := ui.NewTester(a.tbView, tbMaxW, 48)
	defer tt.Close()
	tt.Advance(time.Second)
	cover, ok := tt.AccessByRole(ui.RoleButton, "打开 Cloudy")
	if !ok {
		t.Fatal("no cover")
	}
	click := func(wantOpen, wantMinimized int) {
		t.Helper()
		tt.ClickAt(cover.Bounds.Center())
		a.tb.live.changed()
		tt.Frame()
		if opened != wantOpen || minimized != wantMinimized {
			t.Fatalf("opened %d, minimized %d, want %d and %d", opened, minimized, wantOpen, wantMinimized)
		}
	}
	click(1, 0)
	click(1, 1)
	click(2, 1)
	active = false // another app came forward before the next redraw
	click(3, 1)
}

// Dragged by the cover, the taskbar lyrics stay where they are let go, and the
// drag clicks nothing; a press that hardly moves opens Cloudy as before.
func TestTaskbarLyricsDrag(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings() // the lyrics off: no window is made
	a.pl.Cue([]music.Track{fixtureTrack(7, music.Track{Name: "宝船", Duration: 200000})})
	a.tb.layout = tbLayout{ok: true, dpi: 96, bar: tbRect{0, 1032, 1920, 1080}, gaps: []tbRect{{8, 1032, 700, 1080}, {1200, 1032, 1600, 1080}}}
	a.tb.layout.left, a.tb.layout.right = a.tb.layout.gaps[0], a.tb.layout.gaps[1]
	opened, pointer, real := 0, int32(20), tbPointer
	tbOpen, tbPointer = func(*app) { opened++ }, func() int32 { return pointer }
	t.Cleanup(func() { tbOpen, tbPointer = (*app).showMain, real })
	tt := ui.NewTester(a.tbView, 1920, 48) // the window is over all of the taskbar
	defer tt.Close()
	tt.Advance(time.Second)
	cover := func() ui.Point {
		n, ok := tt.AccessByRole(ui.RoleButton, "打开 Cloudy")
		if !ok {
			t.Fatal("no cover")
		}
		return n.Bounds.Center()
	}
	press := func() ui.Point {
		at := cover()
		pointer = int32(at.X)
		tt.Press(at, 0)
		return at
	}
	move := func(at ui.Point, by int32) ui.Point {
		pointer += by
		at.X += float32(by)
		tt.MoveTo(at)
		return at
	}
	drag := func(by int32) {
		tt.Release(move(press(), by))
		tt.Advance(time.Second)
	}
	drag(3)
	if opened != 1 || a.settings.TaskbarLyricsSide != "" {
		t.Errorf("a press moving 3 opened %d times, side %q", opened, a.settings.TaskbarLyricsSide)
	}
	was := cover().X
	drag(200)
	if opened != 1 {
		t.Error("letting go of a drag clicked the cover")
	}
	if room, left := a.tbRoom(); a.settings.TaskbarLyricsSide != "custom" || !left || room.L != 208 || cover().X != was+200 {
		t.Errorf("dragged 200 right of 8: side %q, room %v (left %v), the cover from %v to %v", a.settings.TaskbarLyricsSide, room, left, was, cover().X)
	}
	// Along the gap and against its end, the cover goes one way and in small
	// steps, also as it sticks to the end and comes off it.
	at := press()
	for i := 0; i < 100; i++ {
		was := cover().X
		at = move(at, 6)
		tt.Advance(16 * time.Millisecond)
		if by := cover().X - was; by < 0 || by > 18 {
			t.Fatalf("with the pointer at %d, 6 further, the cover went %v", pointer, by)
		}
		if at.X > 700 {
			break
		}
	}
	tt.Release(at)
	drag(-300)
	// Another button pressed meanwhile lets nothing go, and a taskbar with
	// no room left puts them back where they were.
	spot := a.settings.TaskbarLyricsSpot
	at = move(press(), 90)
	a.tbDragged(ui.PointerEvent{Kind: ui.PointerPress, Button: 2}, tbDragView{})
	if !a.tb.drag.on {
		t.Error("a right press ended the drag")
	}
	a.settings.TaskbarLyrics = true
	a.tb.layout.gaps, a.tb.layout.left, a.tb.layout.right = nil, tbRect{}, tbRect{}
	a.placeTaskbarLyrics()
	a.settings.TaskbarLyrics = false
	tt.Release(move(at, 100))
	if got := a.settings.TaskbarLyricsSpot; a.tb.drag.on || got != spot {
		t.Errorf("their room gone while dragged: drag %v, spot from %+v to %+v", a.tb.drag.on, spot, got)
	}
}

// The words take the color chosen at once, whatever the taskbar's theme is,
// and go back to the taskbar's own (#872).
func TestTaskbarLyricsInk(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.pl.Cue([]music.Track{fixtureTrack(7, music.Track{Name: "宝船", Duration: 200000})})
	tt := ui.NewTester(a.tbView, tbMaxW, 48)
	defer tt.Close()
	// light reports whether the song's name is drawn lighter than what is
	// around it.
	light := func() bool {
		tt.Advance(time.Second)
		tt.Frame()
		at, ok := tt.Find("宝船")
		if !ok {
			t.Fatalf("no name in %q", tt.Texts())
		}
		img := tt.Image()
		k := float32(img.Bounds().Dx()) / tbMaxW
		lo, hi := 255, 0
		for y := int(at.Y * k); y < int((at.Y+at.H)*k); y++ {
			for x := int(at.X * k); x < int((at.X+at.W)*k); x++ {
				v := int(img.RGBAAt(x, y).G)
				lo, hi = min(lo, v), max(hi, v)
			}
		}
		around := int(img.RGBAAt(int(at.X*k)-2, int(at.Y*k)).G)
		return hi-around > around-lo
	}
	for _, dark := range []bool{true, false} {
		a.thumbDark = dark
		for _, c := range []struct {
			ink  string
			want bool
		}{{"light", true}, {"dark", false}, {"", dark}, {"?", dark}} {
			a.setTaskbarInk(c.ink)
			if got := light(); got != c.want {
				t.Errorf("a dark taskbar %v, ink %q: light words %v, want %v", dark, c.ink, got, c.want)
			}
		}
	}
}

// Narrow Windows 11 taskbars scale cover, lyrics and hover buttons so neither
// the second line nor the controls clip at the bottom (#1017), while standard
// 48-DIP taskbars keep their original dimensions unchanged.
func TestTaskbarLyricsNarrowHeights(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	std := a.tbMetricsFor(48)
	wantStd := tbMetrics{
		cover:     tbCover,
		gap:       tbGap,
		pad:       tbPad,
		mainSize:  tbMainSize,
		subSize:   tbSubSize,
		lineGap:   tbLineGap,
		showSub:   true,
		button:    tbButton,
		icon:      tbIcon,
		playIcon:  tbPlayIcon,
		buttonGap: tbButtonGap,
	}
	if std != wantStd {
		t.Fatalf("48-DIP metrics = %+v, want unchanged standard %+v", std, wantStd)
	}

	const (
		mainText = "晚风吹过长安街 Night"
		subText  = "周深 / 繁星乐团 gjp"
	)
	checkHeight := func(t *testing.T, barH float32, dpi int, withLayout bool) {
		t.Helper()
		a := newTestApp()
		a.settings = defaultSettings()
		a.pl.Cue([]music.Track{fixtureTrack(7, music.Track{
			Name:     mainText,
			Artists:  []music.Artist{{Name: subText}},
			Duration: 200000,
		})})
		if withLayout {
			pxH := tbPx(barH, dpi)
			bar := tbRect{0, 1440 - pxH, 2560, 1440}
			gap := tbRect{tbPx(16, dpi), bar.T, tbPx(500, dpi), bar.B}
			a.tb.layout = tbLayout{
				ok:    true,
				win11: true,
				dpi:   dpi,
				bar:   bar,
				gaps:  []tbRect{gap},
				left:  gap,
				right: gap,
			}
		}
		m := a.tbMetricsFor(barH)
		t.Logf("barH=%.0f dpi=%d layout=%v -> metrics=%+v", barH, dpi, withLayout, m)

		tt := ui.NewTester(a.tbView, tbMaxW, barH)
		defer tt.Close()
		tt.Advance(time.Second)
		tt.Frame()

		const eps = 0.5
		checkBounds := func(name string, r ui.Rect) {
			t.Helper()
			if r.H <= 0 || r.W <= 0 {
				t.Errorf("barH=%.0f %s has empty bounds %+v", barH, name, r)
				return
			}
			if r.Y < -eps || r.Y+r.H > barH+eps {
				t.Errorf("barH=%.0f %s clipped: bounds=%+v outside [0, %.1f]", barH, name, r, barH)
			}
		}

		cover, ok := tt.AccessByRole(ui.RoleButton, "打开 Cloudy")
		if !ok {
			t.Fatalf("barH=%.0f: missing cover button", barH)
		}
		checkBounds("cover", cover.Bounds)

		mainRect, ok := tt.Find(mainText)
		if !ok {
			t.Fatalf("barH=%.0f: missing main text %q in %q", barH, mainText, tt.Texts())
		}
		checkBounds("main", mainRect)
		t.Logf("barH=%.0f main=%+v", barH, mainRect)

		if m.showSub {
			subRect, ok := tt.Find(subText)
			if !ok {
				t.Fatalf("barH=%.0f: expected sub text %q in %q", barH, subText, tt.Texts())
			}
			checkBounds("sub", subRect)
			if subRect.Y < mainRect.Y+mainRect.H-eps {
				t.Errorf("barH=%.0f: sub %+v overlaps main %+v", barH, subRect, mainRect)
			}
			t.Logf("barH=%.0f sub=%+v", barH, subRect)
		} else if tt.HasText(subText) {
			t.Errorf("barH=%.0f: expected sub text hidden when showSub=false", barH)
		}

		if err := tt.Hover("打开 Cloudy"); err != nil {
			t.Fatalf("barH=%.0f: hover cover: %v", barH, err)
		}
		tt.Advance(time.Second)
		tt.Frame()
		for _, label := range []string{"喜欢", "上一首", "播放/暂停", "下一首"} {
			btn, ok := tt.AccessByRole(ui.RoleButton, label)
			if !ok {
				t.Fatalf("barH=%.0f: missing hover button %q", barH, label)
			}
			checkBounds("button:"+label, btn.Bounds)
		}
	}

	cases := []struct {
		name       string
		barH       float32
		dpi        int
		withLayout bool
	}{
		{"48dip-100pct", 48, 96, true},
		{"40dip-125pct", 40, 120, true},
		{"36dip-150pct", 36, 144, true},
		{"32dip-150pct", 32, 144, true},
		{"32dip-100pct-nolayout", 32, 96, false},
		{"28dip-100pct", 28, 96, true},
		{"24dip-ultranarrow", 24, 96, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkHeight(t, c.barH, c.dpi, c.withLayout)
		})
	}

	// Changing the taskbar height in tbLayout invalidates tbWidth cache and
	// updates cover size on the live view.
	t.Run("dynamic-height-change", func(t *testing.T) {
		a := newTestApp()
		a.settings = defaultSettings()
		a.pl.Cue([]music.Track{fixtureTrack(7, music.Track{
			Name:     mainText,
			Artists:  []music.Artist{{Name: subText}},
			Duration: 200000,
		})})
		setBar := func(barH float32, dpi int) {
			pxH := tbPx(barH, dpi)
			bar := tbRect{0, 1440 - pxH, 2560, 1440}
			gap := tbRect{tbPx(16, dpi), bar.T, tbPx(600, dpi), bar.B}
			a.tb.layout = tbLayout{ok: true, win11: true, dpi: dpi, bar: bar, gaps: []tbRect{gap}, left: gap, right: gap}
		}
		setBar(48, 144)
		tt := ui.NewTester(a.tbView, tbMaxW, 48)
		defer tt.Close()
		tt.Advance(time.Second)
		w48 := a.tb.want
		c48, ok := tt.AccessByRole(ui.RoleButton, "打开 Cloudy")
		if !ok {
			t.Fatal("missing cover at 48 DIP")
		}

		setBar(32, 144)
		a.tb.live.changed()
		tt.Advance(time.Second)
		tt.Frame()
		w32 := a.tb.want
		c32, ok := tt.AccessByRole(ui.RoleButton, "打开 Cloudy")
		if !ok {
			t.Fatal("missing cover at 32 DIP")
		}
		if c32.Bounds.H >= c48.Bounds.H {
			t.Errorf("cover height did not shrink from 48 to 32 DIP: %.1f -> %.1f", c48.Bounds.H, c32.Bounds.H)
		}
		if w32 >= w48 {
			t.Errorf("tbWidth did not remeasure smaller from 48 to 32 DIP: %.1f -> %.1f", w48, w32)
		}
	})
}

// With NM_FRAMES set, saves screenshots of the taskbar lyrics at standard and
// narrow taskbar heights (resting and hovered, dark and light taskbar).
func TestTaskbarLyricsNarrowFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to save taskbar lyrics screenshots")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	save := func(name string, src *image.RGBA, bg color.RGBA) {
		t.Helper()
		dst := image.NewRGBA(src.Bounds())
		draw.Draw(dst, dst.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
		draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Over)
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, dst); err != nil {
			t.Fatal(err)
		}
	}

	const (
		mainText = "晚风吹过长安街 Night Wind"
		subText  = "周深 / 繁星乐团 — 繁华落尽"
	)
	for _, barH := range []float32{48, 40, 36, 32, 28} {
		for _, dark := range []bool{true, false} {
			theme := "light"
			bg := color.RGBA{243, 243, 243, 255}
			if dark {
				theme = "dark"
				bg = color.RGBA{32, 32, 32, 255}
			}
			a := newTestApp()
			a.settings = defaultSettings()
			a.thumbDark = dark
			a.pl.Cue([]music.Track{fixtureTrack(7, music.Track{
				Name:     mainText,
				Artists:  []music.Artist{{Name: subText}},
				Duration: 200000,
			})})
			pxH := tbPx(barH, 144)
			bar := tbRect{0, 1440 - pxH, 2560, 1440}
			gap := tbRect{tbPx(8, 144), bar.T, tbPx(420, 144), bar.B}
			a.tb.layout = tbLayout{ok: true, win11: true, dpi: 144, bar: bar, gaps: []tbRect{gap}, left: gap, right: gap}

			tt := ui.NewTester(a.tbView, tbMaxW, barH)
			tt.Advance(time.Second)
			tt.Frame()
			save(fmt.Sprintf("tb_%02d_%s_rest", int(barH), theme), tt.Image(), bg)

			if err := tt.Hover("打开 Cloudy"); err != nil {
				tt.Close()
				t.Fatal(err)
			}
			tt.Advance(time.Second)
			tt.Frame()
			save(fmt.Sprintf("tb_%02d_%s_hover", int(barH), theme), tt.Image(), bg)
			tt.Close()
		}
	}
}
