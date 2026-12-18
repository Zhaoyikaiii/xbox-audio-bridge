package tray

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	loginKey   = `Software\Microsoft\Windows\CurrentVersion\Run`
	loginValue = "xboxpipe"
)

// Always start the idle tray. Never save command-line options, device names
// or a command that starts a Remote Play session in a login entry.
func loginCommand(exe string) string {
	if strings.EqualFold(filepath.Base(exe), "xboxpipe.exe") {
		tray := filepath.Join(filepath.Dir(exe), "xboxpipe-tray.exe")
		if info, err := os.Stat(tray); err == nil && info.Mode().IsRegular() {
			exe = tray
		} else {
			return `"` + exe + `" tray`
		}
	}
	return `"` + exe + `"`
}

func loginEnabled(path string) (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(loginValue)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return value != "", err
}

func setLogin(path, exe string, enable bool) error {
	if !enable {
		key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
		if err == nil {
			defer key.Close()
			err = key.DeleteValue(loginValue)
		}
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(loginValue, loginCommand(exe))
}

func toggleLogin() error {
	on, err := loginEnabled(loginKey)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return setLogin(loginKey, exe, !on)
}
