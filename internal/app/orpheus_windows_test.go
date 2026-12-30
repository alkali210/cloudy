package app

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Registering and unregistering the per-user orpheus:// handler writes HKCU,
// restores any pre-existing per-user handler, and refuses to clobber another app.
func TestOrpheusRegistryLifecycle(t *testing.T) {
	const root = `Software\CloudyTest\OrpheusTest`
	oldReg, oldBackup, oldExe, oldNotify := orpheusRegPath, orpheusBackupPath, orpheusExePath, orpheusNotifyShell
	orpheusRegPath = root + `\Classes\orpheus`
	orpheusBackupPath = root + `\Backup`
	orpheusExePath = func() (string, error) { return `C:\Apps\Cloudy\cloudy.exe`, nil }
	notified := 0
	orpheusNotifyShell = func() { notified++ }
	t.Cleanup(func() {
		deleteKeyTree(registry.CURRENT_USER, root)
		orpheusRegPath, orpheusBackupPath, orpheusExePath, orpheusNotifyShell = oldReg, oldBackup, oldExe, oldNotify
	})

	// Case 1: Clean HKCU (typical when official client is in HKLM).
	if orpheusRegistered() {
		t.Fatal("expected unregistered before registerOrpheus")
	}
	if err := registerOrpheus(); err != nil {
		t.Skip("no registry access:", err)
	}
	if !orpheusRegistered() {
		t.Fatal("expected orpheusRegistered() == true after registerOrpheus")
	}
	if _, ok := regReadString(registry.CURRENT_USER, orpheusRegPath, "URL Protocol"); !ok {
		t.Fatal("URL Protocol value missing")
	}
	if cmd, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, ""); !ok || cmd != `"C:\Apps\Cloudy\cloudy.exe" "%1"` {
		t.Fatalf("command = %q (ok=%v)", cmd, ok)
	}
	if err := unregisterOrpheus(); err != nil {
		t.Fatalf("unregisterOrpheus: %v", err)
	}
	if orpheusRegistered() || regKeyExists(registry.CURRENT_USER, orpheusRegPath) {
		t.Fatal("expected HKCU key removed after unregister")
	}

	// Case 2: Pre-existing custom HKCU handler is backed up and restored.
	const prevCmd = `"D:\Custom\music.exe" --webcmd="%1"`
	const prevIcon = `D:\Custom\music.exe,0`
	for _, v := range [][3]string{
		{orpheusRegPath, "", "URL:Custom"},
		{orpheusRegPath, "URL Protocol", ""},
		{orpheusRegPath + `\DefaultIcon`, "", prevIcon},
		{orpheusRegPath + `\shell\open\command`, "", prevCmd},
	} {
		if err := regWriteString(registry.CURRENT_USER, v[0], v[1], v[2]); err != nil {
			t.Fatalf("seed prior handler: %v", err)
		}
	}
	if err := registerOrpheus(); err != nil {
		t.Fatalf("register over prior handler: %v", err)
	}
	if !orpheusRegistered() {
		t.Fatal("expected registered over prior handler")
	}
	if err := unregisterOrpheus(); err != nil {
		t.Fatalf("unregister with restore: %v", err)
	}
	if got, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, ""); !ok || got != prevCmd {
		t.Fatalf("restored command = %q (ok=%v), want %q", got, ok, prevCmd)
	}
	if got, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\DefaultIcon`, ""); !ok || got != prevIcon {
		t.Fatalf("restored icon = %q (ok=%v), want %q", got, ok, prevIcon)
	}
	if regKeyExists(registry.CURRENT_USER, orpheusBackupPath) {
		t.Fatal("backup key should be cleaned up after restore")
	}

	// Case 3: Another app replaces command after Cloudy registered -> do not clobber.
	if err := registerOrpheus(); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	const otherCmd = `"D:\Other\player.exe" "%1"`
	if err := regWriteString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, "", otherCmd); err != nil {
		t.Fatalf("overwrite command: %v", err)
	}
	if orpheusRegistered() {
		t.Fatal("expected unregistered when another app overwrote command")
	}
	if err := unregisterOrpheus(); err != nil {
		t.Fatalf("unregister after overwrite: %v", err)
	}
	if got, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, ""); !ok || got != otherCmd {
		t.Fatalf("unregister clobbered another app's command: %q (ok=%v)", got, ok)
	}
	if notified == 0 {
		t.Fatal("expected SHChangeNotify callback to be invoked")
	}
}
