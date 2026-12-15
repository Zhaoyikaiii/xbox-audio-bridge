package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func terminal() (read func() (uint16, bool), restore func(), err error) {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return nil, nil, err
	}
	if err := windows.SetConsoleMode(h, (mode|windows.ENABLE_PROCESSED_INPUT)&^(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT)); err != nil {
		return nil, nil, err
	}
	return func() (uint16, bool) {
		var key uint16
		var n uint32
		err := windows.ReadConsole(h, &key, 1, &n, nil)
		return key, err == nil && n != 0
	}, func() { windows.SetConsoleMode(h, mode) }, nil
}

const liveKBM = true
