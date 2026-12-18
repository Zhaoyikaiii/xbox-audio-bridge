package tray

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/sys/windows/registry"
)

func TestTrayLogin(t *testing.T) {
	dir := t.TempDir()
	path := `Software\xboxpipe-test-` + uuid.NewString()
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, path) })
	if on, err := loginEnabled(path); err != nil || on {
		t.Fatal(on, err)
	}
	exe := filepath.Join(dir, "路径 with spaces", "xboxpipe.exe")
	if loginCommand(exe) != `"`+exe+`" tray` {
		t.Fatal("CLI must select tray mode")
	}
	tray := filepath.Join(filepath.Dir(exe), "xboxpipe-tray.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tray, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{exe, tray} {
		if err := setLogin(path, file, true); err != nil {
			t.Fatal(err)
		}
		if on, err := loginEnabled(path); err != nil || !on {
			t.Fatal(on, err)
		}
		key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		got, _, err := key.GetStringValue(loginValue)
		key.Close()
		if err != nil || got != `"`+tray+`"` {
			t.Fatal(got, err)
		}
		if err := setLogin(path, file, false); err != nil {
			t.Fatal(err)
		}
		if on, err := loginEnabled(path); err != nil || on {
			t.Fatal(on, err)
		}
	}
}
