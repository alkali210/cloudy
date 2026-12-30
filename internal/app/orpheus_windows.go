package app

import (
	"errors"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	canRegisterOrpheus = true
	orpheusCommand     = `\shell\open\command`
)

var (
	orpheusRoot        = `Software`
	orpheusExePath     = os.Executable
	orpheusHandler     = protocolExecutable
	orpheusNotifyShell = func() {
		windows.NewLazySystemDLL("shell32.dll").NewProc("SHChangeNotify").Call(0x08000000, 0, 0, 0)
	}
	assocQueryString = windows.NewLazySystemDLL("shlwapi.dll").NewProc("AssocQueryStringW")
)

// Ask the shell, not just Classes: the user's choice of a different ProgID
// takes precedence over a per-user protocol command.
func protocolExecutable(scheme string) string {
	const assocIsProtocol, assocExecutable = 0x1000, 2
	name, err := windows.UTF16PtrFromString(scheme)
	if err != nil {
		return ""
	}
	var buf [windows.MAX_PATH]uint16
	out := buf[:]
	for {
		n := uint32(len(out))
		hr, _, _ := assocQueryString.Call(assocIsProtocol, assocExecutable, uintptr(unsafe.Pointer(name)), 0,
			uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&n)))
		if hr == 0 {
			return windows.UTF16ToString(out)
		}
		if hr != 1 || n <= uint32(len(out)) { // S_FALSE: the buffer was too small.
			return ""
		}
		out = make([]uint16, n)
	}
}

func orpheusRegistered() bool {
	if isolatedProfile {
		return false
	}
	exe, err := orpheusExePath()
	return err == nil && strings.EqualFold(orpheusHandler("orpheus"), exe)
}

// Only the open command of an existing, plain URL handler is ever replaced.
// Keep its original type and value in Cloudy's own class, not in the other
// application's key. Windows alone writes UserChoice.
type orpheusKeys struct {
	protocol, class, capabilities, apps, progID, command string
}

func orpheusPaths() (orpheusKeys, error) {
	if isolatedProfile {
		return orpheusKeys{}, errors.New("测试配置不注册协议关联")
	}
	exe, err := orpheusExePath()
	if err != nil {
		return orpheusKeys{}, err
	}
	progID := appProgID() + ".Orpheus"
	return orpheusKeys{
		protocol:     orpheusRoot + `\Classes\orpheus`,
		class:        orpheusRoot + `\Classes\` + progID,
		capabilities: orpheusRoot + `\Cloudy\Orpheus\Capabilities`,
		apps:         orpheusRoot + `\RegisteredApplications`,
		progID:       progID, command: `"` + exe + `" "%1"`,
	}, nil
}

func orpheusRead(path, name string) (string, uint32, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return "", 0, err
	}
	defer k.Close()
	return k.GetStringValue(name)
}

func orpheusWrite(path, name, value string, typ uint32) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if typ == registry.EXPAND_SZ {
		return k.SetExpandStringValue(name, value)
	}
	return k.SetStringValue(name, value)
}

func orpheusDelete(path, name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		err = k.DeleteValue(name)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

func registerOrpheus() error {
	p, err := orpheusPaths()
	if err != nil {
		return err
	}
	// Advertise a distinct ProgID so Windows can offer Cloudy even when
	// another application has an explicit default or uses DelegateExecute.
	previous, _, err := orpheusRead(p.class+orpheusCommand, "")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	for _, v := range [][3]string{
		{p.class, "", "URL:Cloudy"},
		{p.class, "URL Protocol", ""},
		{p.class + orpheusCommand, "", p.command},
		{p.capabilities, "ApplicationName", "Cloudy"},
		{p.capabilities, "ApplicationDescription", "用 Cloudy 打开网易云音乐网页链接"},
		{p.capabilities + `\URLAssociations`, "orpheus", p.progID},
		{p.apps, "Cloudy.Orpheus", p.capabilities},
	} {
		if err := orpheusWrite(v[0], v[1], v[2], registry.SZ); err != nil {
			return err
		}
	}
	if err := p.override(previous); err != nil {
		return err
	}
	orpheusNotifyShell()
	if !orpheusRegistered() {
		// A protected default wins. Leave Cloudy available in Settings,
		// but don't leave an invisible override underneath that default.
		defer orpheusNotifyShell()
		return p.restore()
	}
	return nil
}

func (p orpheusKeys) override(previous string) error {
	path := p.protocol + orpheusCommand
	old, typ, err := orpheusRead(path, "")
	switch {
	case errors.Is(err, registry.ErrNotExist):
		// Create a fallback only in an unused slot. A partial or delegated
		// registration isn't ours to complete or remove.
		k, existing, err := registry.CreateKey(registry.CURRENT_USER, p.protocol, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		if existing {
			return nil
		}
		if err := orpheusDelete(p.class, "PreviousCommand"); err != nil {
			return err
		}
		if err := k.SetStringValue("URL Protocol", ""); err != nil {
			return err
		}
	case err != nil:
		return err
	case previous != "" && strings.EqualFold(old, previous):
		// Re-registering or moving Cloudy keeps the original backup.
	default:
		if _, _, err := orpheusRead(path, "DelegateExecute"); !errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if _, _, err := orpheusRead(p.protocol, "URL Protocol"); err != nil {
			return nil
		}
		// A different app may have taken over since the last enable.
		if err := orpheusWrite(p.class, "PreviousCommand", old, typ); err != nil {
			return err
		}
	}
	return orpheusWrite(path, "", p.command, registry.SZ)
}

func (p orpheusKeys) restore() error {
	path := p.protocol + orpheusCommand
	got, _, err := orpheusRead(path, "")
	if errors.Is(err, registry.ErrNotExist) || err == nil && !strings.EqualFold(got, p.command) {
		return nil // already removed or replaced by another player
	}
	if err != nil {
		return err
	}
	old, typ, err := orpheusRead(p.class, "PreviousCommand")
	if err == nil {
		return orpheusWrite(path, "", old, typ)
	}
	if !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	// We created the fallback. Remove only our values and empty keys, not
	// custom verbs or other values written since registration.
	if err := orpheusDelete(path, ""); err != nil {
		return err
	}
	if v, typ, err := orpheusRead(p.protocol, "URL Protocol"); err == nil && v == "" && typ == registry.SZ {
		if err := orpheusDelete(p.protocol, "URL Protocol"); err != nil {
			return err
		}
	}
	for _, sub := range []string{orpheusCommand, `\shell\open`, `\shell`, ""} {
		k, err := registry.OpenKey(registry.CURRENT_USER, p.protocol+sub, registry.READ)
		if err != nil {
			return err
		}
		info, err := k.Stat()
		k.Close()
		if err != nil || info.SubKeyCount != 0 || info.ValueCount != 0 {
			return err
		}
		if err := registry.DeleteKey(registry.CURRENT_USER, p.protocol+sub); err != nil {
			return err
		}
	}
	return nil
}

// Also used by the uninstaller. Never remove another installation's entry.
func unregisterOrpheus() error {
	p, err := orpheusPaths()
	if err != nil {
		return err
	}
	owner, _, err := orpheusRead(p.class+orpheusCommand, "")
	if errors.Is(err, registry.ErrNotExist) || err == nil && !strings.EqualFold(owner, p.command) {
		return nil
	}
	if err != nil {
		return err
	}
	defer orpheusNotifyShell()
	if err := p.restore(); err != nil {
		return err
	}
	if v, _, err := orpheusRead(p.apps, "Cloudy.Orpheus"); err == nil && v == p.capabilities {
		if err := orpheusDelete(p.apps, "Cloudy.Orpheus"); err != nil {
			return err
		}
	}
	for _, path := range []string{p.capabilities, p.class} {
		if err := deleteKeyTree(registry.CURRENT_USER, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}
