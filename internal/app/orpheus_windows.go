package app

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// canRegisterOrpheus reports whether Cloudy can take over the current user's
// orpheus:// URL protocol handler (Windows HKCU\Software\Classes\orpheus).
const canRegisterOrpheus = true

// Registry paths and helpers; tests replace them to stay off the real HKCU key.
var (
	orpheusRegPath     = `Software\Classes\orpheus`
	orpheusBackupPath  = `Software\Cloudy\OrpheusBackup`
	orpheusExePath     = os.Executable
	orpheusNotifyShell = func() {
		windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
	}
)

const orpheusOwnedValue = "CloudyOwned"

func orpheusCommandFor(exe string) string {
	return `"` + exe + `" "%1"`
}

func regReadString(root registry.Key, path, name string) (string, bool) {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return "", false
	}
	return v, true
}

func regWriteString(root registry.Key, path, name, value string) error {
	k, _, err := registry.CreateKey(root, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, value)
}

func regKeyExists(root registry.Key, path string) bool {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

// backupExistingOrpheus saves a pre-existing per-user orpheus:// registration
// that Cloudy did not create so turning the switch off restores it cleanly.
func backupExistingOrpheus() error {
	if !regKeyExists(registry.CURRENT_USER, orpheusRegPath) {
		return nil
	}
	if regKeyExists(registry.CURRENT_USER, orpheusBackupPath) {
		return nil
	}
	if owned, ok := regReadString(registry.CURRENT_USER, orpheusRegPath, orpheusOwnedValue); ok && owned == "1" {
		return nil
	}
	if err := regWriteString(registry.CURRENT_USER, orpheusBackupPath, "Present", "1"); err != nil {
		return err
	}
	for _, entry := range []struct{ sub, name, dst string }{
		{"", "", "Default"},
		{"", "URL Protocol", "URLProtocol"},
		{`\DefaultIcon`, "", "DefaultIcon"},
		{`\shell\open\command`, "", "Command"},
	} {
		if v, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+entry.sub, entry.name); ok {
			if err := regWriteString(registry.CURRENT_USER, orpheusBackupPath, entry.dst, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// restoreOrpheusBackup restores a previously backed-up HKCU orpheus:// handler
// if one was recorded, and removes the backup key.
func restoreOrpheusBackup() error {
	if !regKeyExists(registry.CURRENT_USER, orpheusBackupPath) {
		return nil
	}
	for _, entry := range []struct{ src, sub, name string }{
		{"Default", "", ""},
		{"URLProtocol", "", "URL Protocol"},
		{"DefaultIcon", `\DefaultIcon`, ""},
		{"Command", `\shell\open\command`, ""},
	} {
		if v, ok := regReadString(registry.CURRENT_USER, orpheusBackupPath, entry.src); ok {
			if err := regWriteString(registry.CURRENT_USER, orpheusRegPath+entry.sub, entry.name, v); err != nil {
				return err
			}
		}
	}
	if err := deleteKeyTree(registry.CURRENT_USER, orpheusBackupPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// registerOrpheus registers Cloudy as the current user's orpheus:// URL
// protocol handler under HKCU\Software\Classes\orpheus, overriding any
// machine-wide official client entry without requiring elevation.
func registerOrpheus() error {
	if isolatedProfile {
		return errors.New("测试配置不注册协议关联")
	}
	exe, err := orpheusExePath()
	if err != nil {
		return err
	}
	cmd := orpheusCommandFor(exe)
	if existing, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, ""); !ok || !strings.EqualFold(existing, cmd) {
		if err := backupExistingOrpheus(); err != nil {
			return err
		}
	}
	for _, v := range [][3]string{
		{orpheusRegPath, "", "URL:NetEase Cloud Music (Cloudy)"},
		{orpheusRegPath, "URL Protocol", ""},
		{orpheusRegPath, orpheusOwnedValue, "1"},
		{orpheusRegPath + `\DefaultIcon`, "", exe + ",0"},
		{orpheusRegPath + `\shell\open\command`, "", cmd},
	} {
		if err := regWriteString(registry.CURRENT_USER, v[0], v[1], v[2]); err != nil {
			return err
		}
	}
	orpheusNotifyShell()
	return nil
}

// orpheusRegistered reports whether HKCU\Software\Classes\orpheus currently
// dispatches to this Cloudy executable.
func orpheusRegistered() bool {
	if isolatedProfile {
		return false
	}
	exe, err := orpheusExePath()
	if err != nil {
		return false
	}
	got, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, "")
	return ok && strings.EqualFold(got, orpheusCommandFor(exe))
}

// unregisterOrpheus removes Cloudy's per-user orpheus:// override and restores
// any prior HKCU handler (or falls back to HKLM's official client entry).
func unregisterOrpheus() error {
	if isolatedProfile {
		return errors.New("测试配置不注册协议关联")
	}
	exe, err := orpheusExePath()
	if err != nil {
		return err
	}
	if !regKeyExists(registry.CURRENT_USER, orpheusRegPath) {
		if err := deleteKeyTree(registry.CURRENT_USER, orpheusBackupPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	got, ok := regReadString(registry.CURRENT_USER, orpheusRegPath+`\shell\open\command`, "")
	// Do not clobber another application that replaced HKCU\Software\Classes\orpheus.
	if !ok || !strings.EqualFold(got, orpheusCommandFor(exe)) {
		return nil
	}
	if err := deleteKeyTree(registry.CURRENT_USER, orpheusRegPath); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if err := restoreOrpheusBackup(); err != nil {
		return err
	}
	orpheusNotifyShell()
	return nil
}
