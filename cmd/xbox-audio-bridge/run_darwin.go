package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func terminal() (read func() (uint16, bool), restore func(), err error) {
	fd := int(os.Stdin.Fd())
	mode, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, nil, err
	}
	keys := *mode
	keys.Lflag &^= unix.ICANON | unix.ECHO
	keys.Cc[unix.VMIN] = 1
	keys.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &keys); err != nil {
		return nil, nil, err
	}
	return func() (uint16, bool) {
		var key [1]byte
		n, err := os.Stdin.Read(key[:])
		return uint16(key[0]), err == nil && n != 0
	}, func() { unix.IoctlSetTermios(fd, unix.TIOCSETA, mode) }, nil
}

const liveKBM = false
