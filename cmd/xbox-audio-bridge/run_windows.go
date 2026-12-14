package main

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/sys/windows"

	"xbox-audio-bridge/internal/bridge"
)

func run(parent context.Context, b *bridge.Controller) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer controls(ctx, cancel, b)()
	return b.Run(ctx)
}

func controls(ctx context.Context, cancel context.CancelFunc, b *bridge.Controller) func() {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) != nil || windows.SetConsoleMode(h, (mode|windows.ENABLE_PROCESSED_INPUT)&^(windows.ENABLE_LINE_INPUT|windows.ENABLE_ECHO_INPUT)) != nil {
		return func() {}
	}
	fmt.Println("k keyboard/mouse   m mute   v microphone   +/- volume   s stats   q quit")
	go func() {
		for ctx.Err() == nil {
			var key uint16
			var n uint32
			if windows.ReadConsole(h, &key, 1, &n, nil) != nil || n == 0 {
				return
			}
			switch key {
			case 'k', 'K':
				b.ToggleKBM()
			case 'q', 'Q', 3:
				cancel()
				return
			case 'm', 'M':
				b.SetMuted(!b.Muted())
				fmt.Println("Muted:", b.Muted())
			case 'v', 'V':
				if err := b.SetMicEnabled(!b.MicEnabled()); err != nil {
					fmt.Println(err)
				} else {
					fmt.Println("Microphone requested:", b.MicEnabled())
				}
			case '+', '=', '-':
				step := .05
				if key == '-' {
					step = -step
				}
				b.SetVolume(b.Volume() + step)
				fmt.Printf("Volume %.0f%%\n", b.Volume()*100)
			case 's', 'S':
				b.Report()
			}
		}
	}()
	return func() { windows.SetConsoleMode(h, mode) }
}
