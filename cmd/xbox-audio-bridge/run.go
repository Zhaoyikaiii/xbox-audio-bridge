package main

import (
	"context"
	"fmt"

	"xbox-audio-bridge/internal/bridge"
)

func run(parent context.Context, b *bridge.Controller) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	read, restore, err := terminal()
	if err == nil {
		defer restore()
		fmt.Println(controlHelp)
		go controls(ctx, cancel, b, read)
	}
	return b.Run(ctx)
}

func controls(ctx context.Context, cancel context.CancelFunc, b *bridge.Controller, read func() (uint16, bool)) {
	for ctx.Err() == nil {
		key, ok := read()
		if !ok || ctx.Err() != nil {
			return
		}
		switch key {
		case 'k', 'K':
			if liveKBM {
				b.ToggleKBM()
			}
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
}
