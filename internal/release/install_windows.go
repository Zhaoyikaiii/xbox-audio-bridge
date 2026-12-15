package release

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func lockFile(file *os.File) error {
	var lock windows.Overlapped
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &lock)
}

// Move running images aside before replacing them. Windows can retain their
// file mappings until the processes exit, so a backup may survive this run.
func replace(stage, dir string, files []string) error {
	type change struct {
		path, backup string
		installed    bool
	}
	var changes []change
	rollback := func(cause error) error {
		for i := len(changes) - 1; i >= 0; i-- {
			c := changes[i]
			if c.installed {
				cause = errors.Join(cause, os.Remove(c.path))
			}
			if c.backup != "" {
				cause = errors.Join(cause, os.Rename(c.backup, c.path))
			}
		}
		return cause
	}
	for _, name := range files {
		path := filepath.Join(dir, name)
		c := change{path: path}
		info, err := os.Lstat(path)
		if err == nil {
			if !info.Mode().IsRegular() {
				return rollback(fmt.Errorf("%s is not a regular file", path))
			}
			c.backup = path + ".update-old"
			if err := os.Remove(c.backup); err != nil && !errors.Is(err, os.ErrNotExist) {
				return rollback(fmt.Errorf("close any old Xbox Audio Bridge processes and retry: %w", err))
			}
			if err := os.Rename(path, c.backup); err != nil {
				return rollback(err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return rollback(err)
		}
		changes = append(changes, c)
		if err := os.Rename(filepath.Join(stage, name), path); err != nil {
			return rollback(err)
		}
		changes[len(changes)-1].installed = true
	}
	for _, c := range changes {
		if c.backup != "" {
			_ = os.Remove(c.backup)
		}
	}
	return nil
}
