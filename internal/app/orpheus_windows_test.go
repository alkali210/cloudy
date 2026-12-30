package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Only the temporary hive is visible to the registration code. Model the
// shell's normal fallback to the protocol command unless a test overrides it.
func testOrpheusRegistry(t *testing.T) orpheusKeys {
	t.Helper()
	root, exe, handler, notify := orpheusRoot, orpheusExePath, orpheusHandler, orpheusNotifyShell
	orpheusRoot = fmt.Sprintf(`Software\CloudyTest\%s-%d`, t.Name(), os.Getpid())
	orpheusExePath = func() (string, error) { return `C:\Cloudy Test\Cloudy.exe`, nil }
	orpheusNotifyShell = func() {}
	t.Cleanup(func() {
		if err := deleteKeyTree(registry.CURRENT_USER, orpheusRoot); err != nil && !errors.Is(err, registry.ErrNotExist) {
			t.Error(err)
		}
		orpheusRoot, orpheusExePath, orpheusHandler, orpheusNotifyShell = root, exe, handler, notify
	})
	p, err := orpheusPaths()
	if err != nil {
		t.Fatal(err)
	}
	orpheusHandler = func(scheme string) string {
		cmd, _, _ := orpheusRead(p.protocol+orpheusCommand, "")
		if scheme == "orpheus" && cmd == `"C:\Cloudy Test\Cloudy.exe" "%1"` {
			return `C:\Cloudy Test\Cloudy.exe`
		}
		return ""
	}
	return p
}

func checkOrpheusValue(t *testing.T, path, name, want string, typ uint32) {
	t.Helper()
	got, kind, err := orpheusRead(path, name)
	if err != nil || kind != typ || got != want {
		t.Fatalf(`%s\%s: got %q (%d, %v), want %q (%d)`, path, name, got, kind, err, want, typ)
	}
}

// A fresh registration is removed on uninstall, but only by its own copy.
func TestOrpheusRegistryLifecycle(t *testing.T) {
	p := testOrpheusRegistry(t)
	notified := 0
	orpheusNotifyShell = func() { notified++ }
	if err := registerOrpheus(); err != nil || !orpheusRegistered() {
		t.Fatalf("register: %v, active=%v", err, orpheusRegistered())
	}
	checkOrpheusValue(t, p.protocol, "URL Protocol", "", registry.SZ)
	installed := orpheusExePath
	orpheusExePath = func() (string, error) { return `D:\Other\Cloudy.exe`, nil }
	if err := unregisterOrpheus(); err != nil {
		t.Fatal(err)
	}
	checkOrpheusValue(t, p.protocol+orpheusCommand, "", p.command, registry.SZ)
	orpheusExePath = installed
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"Cloudy.exe", "--unregister-orpheus"}
	if err := Run(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{p.protocol, p.class, p.capabilities} {
		if k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.READ); !errors.Is(err, registry.ErrNotExist) {
			k.Close()
			t.Fatalf("key %s not removed: %v", path, err)
		}
	}
	if _, _, err := orpheusRead(p.apps, "Cloudy.Orpheus"); !errors.Is(err, registry.ErrNotExist) || notified < 2 {
		t.Fatalf("application registration: %v, notifications: %d", err, notified)
	}
}

// Disabling used to drop extra verbs, private values and expandable commands.
func TestOrpheusPreservesExistingClass(t *testing.T) {
	p := testOrpheusRegistry(t)
	const cmd = `"%LOCALAPPDATA%\Player.exe" --webcmd="%1"`
	for _, v := range [][3]string{
		{p.protocol, "", "URL:Custom"}, {p.protocol, "URL Protocol", ""},
		{p.protocol + `\DefaultIcon`, "", "player.exe,0"},
		{p.protocol + `\shell\edit\command`, "", `edit.exe "%1"`},
	} {
		if err := orpheusWrite(v[0], v[1], v[2], registry.SZ); err != nil {
			t.Fatal(err)
		}
	}
	path := p.protocol + orpheusCommand
	if err := orpheusWrite(path, "", cmd, registry.EXPAND_SZ); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := registerOrpheus(); err != nil || !orpheusRegistered() {
			t.Fatalf("registration failed: %v", err)
		}
	}
	if err := orpheusWrite(path, "Private", "new", registry.SZ); err != nil {
		t.Fatal(err)
	}
	if err := unregisterOrpheus(); err != nil {
		t.Fatal(err)
	}
	checkOrpheusValue(t, path, "", cmd, registry.EXPAND_SZ)
	checkOrpheusValue(t, path, "Private", "new", registry.SZ)
	checkOrpheusValue(t, p.protocol+`\shell\edit\command`, "", `edit.exe "%1"`, registry.SZ)
	checkOrpheusValue(t, p.protocol+`\DefaultIcon`, "", "player.exe,0", registry.SZ)
	checkOrpheusValue(t, p.protocol, "", "URL:Custom", registry.SZ)
}

// A player taking over the command invalidates the backup from the first enable.
func TestOrpheusReplacedHandler(t *testing.T) {
	p := testOrpheusRegistry(t)
	path := p.protocol + orpheusCommand
	enable := func() {
		t.Helper()
		if err := registerOrpheus(); err != nil || !orpheusRegistered() {
			t.Fatalf("register: %v", err)
		}
	}
	replace := func(cmd string) {
		t.Helper()
		if err := orpheusWrite(path, "", cmd, registry.SZ); err != nil {
			t.Fatal(err)
		}
	}
	disable := func(want string) {
		t.Helper()
		if err := unregisterOrpheus(); err != nil {
			t.Fatal(err)
		}
		checkOrpheusValue(t, path, "", want, registry.SZ)
	}
	enable()
	replace("A")
	enable()
	replace("B")
	enable()
	disable("B") // not the stale backup of A
	enable()
	replace("C")
	disable("C") // no longer our command
}

// The actual Windows association query must resolve a URL, not a file type.
// Register a unique temporary scheme without touching orpheus or UserChoice.
func TestOrpheusProtocolExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	scheme := fmt.Sprintf("cloudy-test-%d", os.Getpid())
	path := `Software\Classes\` + scheme
	k, exists, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	k.Close()
	if exists {
		t.Fatal("test scheme already exists")
	}
	t.Cleanup(func() {
		if err := deleteKeyTree(registry.CURRENT_USER, path); err != nil {
			t.Error(err)
		}
	})
	if err := orpheusWrite(path, "URL Protocol", "", registry.SZ); err != nil {
		t.Fatal(err)
	}
	if err := orpheusWrite(path+orpheusCommand, "", `"`+exe+`" "%1"`, registry.SZ); err != nil {
		t.Fatal(err)
	}
	if got := protocolExecutable(scheme); !strings.EqualFold(got, exe) {
		t.Fatalf("handler = %q, want %q", got, exe)
	}
}

// A protected Windows default wins; offer Cloudy without claiming success
// or leaving a hidden fallback command in the other player's class.
func TestOrpheusWindowsChoice(t *testing.T) {
	p := testOrpheusRegistry(t)
	orpheusHandler = func(string) string { return `D:\Player.exe` }
	oldOpen := openURL
	t.Cleanup(func() { openURL = oldOpen })
	var opened string
	openURL = func(url string) error { opened = url; return nil }
	a := newTestApp()
	a.setOrpheusHandled(true)
	if a.orpheusHandled() || opened != "ms-settings:defaultapps?registeredAppUser=Cloudy.Orpheus" {
		t.Fatalf("active=%t settings=%q toast=%q", a.orpheusHandled(), opened, a.toast)
	}
	checkOrpheusValue(t, p.apps, "Cloudy.Orpheus", p.capabilities, registry.SZ)
	checkOrpheusValue(t, p.capabilities+`\URLAssociations`, "orpheus", p.progID, registry.SZ)
	checkOrpheusValue(t, p.class+orpheusCommand, "", p.command, registry.SZ)
	if _, _, err := orpheusRead(p.protocol+orpheusCommand, ""); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("unexpected fallback: %v", err)
	}
}
