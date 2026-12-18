//go:build windows && (amd64 || arm64)

package rtc

import (
	"context"
	"errors"
	"time"
)

type menuObservation struct {
	focus menuFocus
	at    time.Time
}

// TurnOffFromMenu is called only after the user requested sleep and
// the selected console kept reporting On. No synthetic desktop input.
func (p *Peer) TurnOffFromMenu(parent context.Context, report func(string)) error {
	ctx, cancel := context.WithTimeout(parent, 18*time.Second)
	latest := make(chan menuObservation, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if err := p.readMenuVideo(ctx, func(m menuImage, t time.Time) {
			o := menuObservation{m.focus(), t}
			select {
			case <-latest:
			default:
			}
			select {
			case latest <- o:
			case <-ctx.Done():
			}
		}); err != nil && ctx.Err() == nil {
			report("decoder_error")
		}
	}()
	defer func() { cancel(); <-stopped }()
	wait := func(target menuFocus, timeout time.Duration) bool {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		start := time.Now()
		var first, last time.Time
		count := 0
		for {
			select {
			case <-stopped:
				return false
			case <-ctx.Done():
				return false
			case <-timer.C:
				return false
			case o := <-latest:
				if o.at.Before(start) || time.Since(o.at) > 160*time.Millisecond {
					continue
				}
				if target == menuUnknown {
					return true
				} // Only verify the video feed is fresh.
				if o.focus != target {
					count = 0
					continue
				}
				if count == 0 || o.at.Sub(last) > 100*time.Millisecond {
					first = o.at
					count = 0
				}
				last = o.at
				count++
				if count >= 4 && last.Sub(first) >= 100*time.Millisecond {
					return true
				}
			}
		}
	}
	if !wait(menuUnknown, 5*time.Second) {
		return errors.New("no live menu video")
	}
	report("video_ready")
	if err := p.SetGamepadAttached(true); err != nil {
		return err
	}
	defer p.SetGamepadAttached(false)
	hold := func(key uint16, duration time.Duration) error {
		ticker := time.NewTicker(16 * time.Millisecond)
		defer ticker.Stop()
		timer := time.NewTimer(duration)
		defer timer.Stop()
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := p.SendGamepad(GamepadState{Buttons: key}); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return p.SendGamepad(GamepadState{})
			case <-ticker.C:
			}
		}
	}
	// Allow remote attachment to settle before holding Guide.
	if err := hold(0, 800*time.Millisecond); err != nil {
		return err
	}
	if err := hold(Nexus, 1800*time.Millisecond); err != nil {
		return err
	}
	if !wait(menuClose, 1700*time.Millisecond) {
		// The first Guide hold can just activate the virtual controller.
		// Guide alone cannot select an item. No direction or confirm is
		// allowed until the complete menu appears with Close selected.
		report("guide_retry")
		if err := hold(Nexus, 1800*time.Millisecond); err != nil {
			return err
		}
		if !wait(menuClose, 1700*time.Millisecond) {
			return errors.New("no verified power menu")
		}
	}
	report("close_selected")
	if err := hold(DPadUp, 85*time.Millisecond); err != nil {
		return err
	}
	if !wait(menuStopStream, 1600*time.Millisecond) {
		return errors.New("unexpected middle option")
	}
	report("stop_stream_selected")
	if err := hold(DPadUp, 85*time.Millisecond); err != nil {
		return err
	}
	if !wait(menuTurnOff, 1600*time.Millisecond) {
		return errors.New("turn off not focused")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Send one down edge only. A disconnect immediately after the press
	// can prevent the neutral release, so always verify real power below.
	if err := p.SendGamepad(GamepadState{Buttons: A}); err != nil {
		return err
	}
	report("turn_off_selected")
	time.Sleep(85 * time.Millisecond)
	_ = p.SendGamepad(GamepadState{})
	return nil
}
