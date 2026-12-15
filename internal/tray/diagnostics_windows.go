package tray

import (
	"errors"
	"log"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

const logLimit = 1 << 20

func logPath() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "xboxpipe", "logs", "tray.log"), nil
}

// The tray mutex ensures one process and log.Logger serializes writes.
// Close after each event so a viewer can read the file while streaming.
type logFile string

func (path logFile) Write(p []byte) (int, error) {
	name := string(path)
	info, err := os.Stat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return 0, err
		}
	case err != nil:
		return 0, err
	case info.Size()+int64(len(p)) > logLimit:
		if err := os.Rename(name, name+".1"); err != nil {
			return 0, err
		}
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	n, err := f.Write(p)
	return n, errors.Join(err, f.Close())
}

func diagnosticLog() *log.Logger {
	path, err := logPath()
	if err != nil {
		return nil
	}
	return log.New(logFile(path), "", log.LstdFlags)
}

func (w *window) openLog() error {
	path, err := logPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	return windows.ShellExecute(windows.Handle(w.hwnd), nil, wide(filepath.Join(dir, "notepad.exe")), wide(windows.EscapeArg(path)), nil, windows.SW_SHOWNORMAL)
}
