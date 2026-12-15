package release

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func lockFile(file *os.File) error {
	return unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}

func replace(stage, dir string, files []string) error {
	return os.Rename(filepath.Join(stage, files[0]), filepath.Join(dir, files[0]))
}
