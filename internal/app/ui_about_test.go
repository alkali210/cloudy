package app

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 关于 gives the QQ group's number to copy, and keeps the message to write
// closed until it is opened.
func TestAboutTalk(t *testing.T) {
	if !showsTalk {
		t.Skip("交流与反馈 is hidden on this fork")
	}
	var copied string
	was := copyText
	defer func() { copyText = was }()
	copyText = func(s string) error { copied = s; return nil }
	a := newTestApp()
	a.settings = defaultSettings()
	a.settingsView.open, a.settingsView.tab = true, settingsAbout
	tt := ui.NewTester(a.view, 1100, 900)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	pane, _ := tt.Find("关于设置项")
	tt.Scroll(ui.Point{X: pane.X + 40, Y: pane.Y + pane.H/2}, 0, 600)
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText(qqGroup) || !tt.HasText("问题和建议") || !tt.HasText("打开诊断日志") {
		t.Fatal("交流与反馈 is not shown whole")
	}
	if tt.HasText("去 GitHub 反馈") {
		t.Fatal("the message is open before it was asked for")
	}
	if err := tt.Click("复制群号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if copied != qqGroup || !tt.HasText("已复制") {
		t.Fatalf("copied %q", copied)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if tt.HasText("已复制") {
		t.Fatal("已复制 stays")
	}
	if err := tt.Click("写反馈"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if !a.feedback.open || !tt.HasText("去 GitHub 反馈") {
		t.Fatal("the message does not open")
	}
}

// On the fork About page, 交流与反馈, the upstream author credit and 发布渠道
// are hidden, while the footer links include 上游项目 nya-owo/cloudy.
func TestAboutForkPage(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.updates = true
	a.settingsView.open, a.settingsView.tab = true, settingsAbout
	tt := ui.NewTester(a.view, 1100, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	if tt.HasText("由 nya 制作") {
		t.Fatal("upstream author credit should be hidden on About page")
	}
	if !tt.HasText("与网易云音乐官方无关") {
		t.Fatal("unofficial disclaimer should remain on About page")
	}
	if tt.HasText("交流与反馈") || tt.HasText(qqGroup) || tt.HasText("问题和建议") {
		t.Fatal("交流与反馈 should be hidden on About page")
	}
	if tt.HasText("发布渠道") {
		t.Fatal("发布渠道 should be hidden on About page")
	}
	for _, want := range []string{"源码", "上游项目 " + appUpstreamName, "原项目 " + appOriginName} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("missing About footer link %q in %q", want, tt.Texts())
		}
	}
	if dir := os.Getenv("NM_FRAMES"); dir != "" {
		for _, dark := range []bool{false, true} {
			tt.SetDark(dark)
			a.redraw()
			tt.Advance(time.Second)
			tt.Frame()
			name := "about-fork-light.png"
			if dark {
				name = "about-fork-dark.png"
			}
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, tt.Image()); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
		}
	}
}
