package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/plugin"
)

// moreToCome is all a release says of other sources.
const moreToCome = "更多音源，敬请期待"

// runsVersion has the app be version for the test, with upstream's release
// plugin-hiding policy active.
func runsVersion(t *testing.T, version string) {
	t.Helper()
	was := appVersion
	wasAlways := alwaysShowPlugins
	appVersion = func() string { return version }
	alwaysShowPlugins = false
	t.Cleanup(func() {
		appVersion = was
		alwaysShowPlugins = wasAlways
	})
}

// bundledApp is an app with the NetEase plugin Cloudy carries, and nobody
// signed in.
func bundledApp(t *testing.T) *app {
	t.Helper()
	withSources(t)
	a := newTestApp()
	a.settings = defaultSettings()
	dir := t.TempDir()
	installedNetEase(t, dir)
	installed, err := discoverPlugins(dir, t.TempDir(), plugin.Host{Sources: sources, Secrets: pluginSecrets{testPluginSecrets{}}})
	if err != nil {
		t.Fatal(err)
	}
	a.plugins.installed = installed
	t.Cleanup(func() { installed[music.NetEase].Close() })
	return a
}

// quiet fails for each text shown that speaks of plugins or other sources.
func quiet(t *testing.T, tt *ui.Tester, where string) {
	t.Helper()
	for _, text := range tt.Texts() {
		if text != moreToCome && (strings.Contains(text, "插件") || strings.Contains(text, "音源") || strings.Contains(text, "主平台")) {
			t.Errorf("%s says %q", where, text)
		}
	}
}

// A release says nothing of plugins, on any page of the settings, in their
// search, the login window or the board; a preview does.
func TestReleaseHidesPlugins(t *testing.T) {
	for _, version := range []string{"1.5.5", "1.5.5-preview.6"} {
		runsVersion(t, version)
		release := version == "1.5.5"
		a := bundledApp(t)
		if a.showsPlugins() == release {
			t.Fatalf("%s: speaks of plugins: %v", version, !release)
		}
		tt := ui.NewTester(a.view, 1200, 3000)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		settle(tt)
		if release {
			quiet(t, tt, "the home page")
		}

		a.login.open, a.login.pick = true, music.NetEase
		a.redraw()
		settle(tt)
		if tt.HasText(moreToCome) != release || tt.HasText("添加插件") == release {
			t.Errorf("%s: the login window: %q", version, tt.Texts())
		}
		if release {
			quiet(t, tt, "the login window")
		}
		a.login.open = false

		a.openSettings()
		settle(tt)
		if _, ok := tt.Find("设置分类：插件"); ok == release {
			t.Errorf("%s: the plugins' page is listed: %v", version, ok)
		}
		if release {
			for cat := settingsCategory(0); cat < settingsCategoryCount; cat++ {
				if cat == settingsPlugins {
					continue
				}
				a.settingsView.tab = cat
				a.redraw()
				settle(tt)
				quiet(t, tt, "the settings' "+settingsCategories[cat].label)
			}
		}
		a.settingsView.query = "插件"
		a.redraw()
		settle(tt)
		if tt.HasText("没有找到「插件」相关的设置") != release {
			t.Errorf("%s: a search for 插件: %q", version, tt.Texts())
		}
	}
}

// The board of a release has no call for sources, and says that NetEase isn't
// ready without speaking of the plugin; the call is kept for a preview.
func TestReleaseBoard(t *testing.T) {
	runsVersion(t, "1.5.5")
	withSources(t)
	real := fetchReleaseNotes
	fetchReleaseNotes = func(context.Context, string) (string, error) { return "- 新功能", nil }
	t.Cleanup(func() { fetchReleaseNotes = real })
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.LastVersion, a.settings.loaded = "1.5.2", true
	a.plugins.installed = map[string]*plugin.Plugin{}
	a.noteVersion("1.5.5")
	a.offerNetEase()
	if w := &a.whatsNew; w.call || !w.plugin || a.settings.SourcesCalled {
		t.Fatalf("the board: %+v, called %v", *w, a.settings.SourcesCalled)
	}
	tt := ui.NewTester(a.view, 1200, 800)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("网易云音乐没有准备好") {
		t.Errorf("the board does not say it: %q", tt.Texts())
	}
	quiet(t, tt, "the board")
}

// The home page of a release without NetEase tries it again in one click, and
// says so in its own words when it fails.
func TestReleaseHomeRetries(t *testing.T) {
	runsVersion(t, "1.5.5")
	withSources(t)
	old := fetchNetEase
	fetchNetEase = func(string) (*plugin.Pending, error) { return nil, errors.New("插件坏了") }
	t.Cleanup(func() { fetchNetEase = old })
	a := newTestApp()
	a.settings = defaultSettings()
	a.plugins.installed = map[string]*plugin.Plugin{}
	a.open(route{page: pageHome})
	tt := ui.NewTester(a.view, 1200, 800)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	settle(tt)
	quiet(t, tt, "the home page")
	if err := tt.Click("重试"); err != nil {
		t.Fatal(err)
	}
	if !a.pluginUI.oneClick {
		t.Fatal("重试 did not install the plugin")
	}
	a.plugins.busy, a.plugins.err = false, errors.New("插件坏了")
	a.redraw()
	tt.Frame()
	if a.toast != netEaseFailed {
		t.Errorf("the failure is said as %q", a.toast)
	}
	quiet(t, tt, "the failure")
	if why := music.MissingSongSource("qq"); strings.Contains(why, "插件") {
		t.Errorf("a song of another source says %q", why)
	}
}

// A release takes no plugin from a link, and speaks of plugins once another
// is installed, for it to be turned off or removed.
func TestReleaseWithAnotherPlugin(t *testing.T) {
	runsVersion(t, "1.5.5")
	a := bundledApp(t)
	a.pluginLink("cloudy://install-plugin?repo=someone/else")
	if m := &a.plugins; m.busy || m.link != "" || m.pending != nil {
		t.Fatal("a link starts an install")
	}
	loadPlugin(t, a, `{"id":"kuwo","name":"酷我","version":"0.1.0"}`, matchScript+accountScript)
	if !a.showsPlugins() {
		t.Fatal("the other plugin cannot be reached")
	}
}

// Fork release builds keep the plugin manager, install links, and login source
// picker available alongside the bundled NetEase plugin.
func TestForkReleaseShowsPlugins(t *testing.T) {
	was := appVersion
	appVersion = func() string { return "1.5.10-rev.4" }
	t.Cleanup(func() { appVersion = was })

	a := bundledApp(t)
	if !a.showsPlugins() {
		t.Fatal("fork release hides plugins")
	}
	tt := ui.NewTester(a.view, 1200, 1400)
	defer tt.Close()
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	settle(tt)

	a.openSettings()
	settle(tt)
	if _, ok := tt.Find("设置分类：插件"); !ok {
		t.Fatal("settings hides 插件 category on fork release")
	}

	a.settingsView.open = false
	a.login.open, a.login.pick = true, music.NetEase
	a.redraw()
	settle(tt)
	if !tt.HasText("添加插件") {
		t.Errorf("login window hides 添加插件: %q", tt.Texts())
	}
	a.login.open = false

	// Removing NetEase after it was seen stays removed on restart, while a
	// fresh profile still installs the bundled NetEase plugin automatically.
	freshDir := t.TempDir()
	seen, err := settleNetEase(freshDir, testPluginSecrets{}, false, false)
	if err != nil || !seen {
		t.Fatalf("fresh settleNetEase: seen=%v err=%v", seen, err)
	}
	removedDir := t.TempDir()
	if _, err := settleNetEase(removedDir, testPluginSecrets{}, true, true); err != nil {
		t.Fatalf("removed settleNetEase: %v", err)
	}
	if _, err := os.Stat(filepath.Join(removedDir, music.NetEase)); !os.IsNotExist(err) {
		t.Fatal("removed NetEase plugin was reinstalled when plugins are enabled")
	}

	// Missing-source copy reports the plugin state rather than the generic
	// release-mode fallback.
	prevStates := sourceStates.Load()
	t.Cleanup(func() { sourceStates.Store(prevStates) })
	a.settings.SourceStates = map[string]string{music.NetEase: string(stateOff)}
	a.publishSourceStates()
	if why := music.WhyMissing(music.NetEase); why != "它的插件已停用" {
		t.Errorf("WhyMissing(netease) = %q, want 它的插件已停用", why)
	}
}
