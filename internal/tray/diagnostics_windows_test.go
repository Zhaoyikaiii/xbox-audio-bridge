package tray

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDiagnosticLog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	path := filepath.Join(dir, "xboxpipe", "logs", "tray.log")
	logger := diagnosticLog()
	if logger == nil {
		t.Fatal("missing logger")
	}
	logger.Print("first")
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasSuffix(data, []byte("first\n")) {
		t.Fatal(string(data), err)
	}
	for range 2 {
		if err := os.Truncate(path, logLimit); err != nil {
			t.Fatal(err)
		}
		logger.Print("next")
		old, err := os.ReadFile(path + ".1")
		if err != nil || len(old) != logLimit || !bytes.HasPrefix(old, data) {
			t.Fatal("rotation failed", err)
		}
		data, err = os.ReadFile(path)
		if err != nil || !bytes.HasSuffix(data, []byte("next\n")) {
			t.Fatal("missing entry", err)
		}
	}
}
