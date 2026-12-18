package bridge

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
	"xboxpipe/internal/rtc"
)

type gamepad interface {
	SetGamepadAttached(bool) error
	SendGamepad(rtc.GamepadState) error
	SetNativeKBMAttached(bool) error
	SendMouse(rtc.MouseState) error
	SendKeyboard(rtc.KeyEvent) error
}

var errWaitForConsole = errors.New("等待主机连接后才可开启键鼠控制")

type capture interface {
	SetHotkey(kbm.ControlAction, kbm.Hotkey) error
	SetSensitivity(float64) error
	StartMode(string, float64, kbm.KeyMap, chan<- kbm.Event) error
	Release() error
	Close()
}

// Serialize transitions separately from session state. The audio path never
// takes this lock. Only the sender goroutine writes reports during capture.
type inputControl struct {
	mu        sync.Mutex
	device    capture
	peer      gamepad
	recording bool
	sender    *sender
}

type sender struct {
	mode       string
	events     chan kbm.Event
	stop, done chan struct{}
}

func (b *Controller) loadPreferences() {
	prefs, err := config.LoadSettings()
	if b.opts.VolumeSet {
		prefs.Volume = b.opts.Volume
	}
	if b.opts.MicSet || b.opts.Mic {
		prefs.MicEnabled = b.opts.Mic
	}
	b.levels.Set(float32(prefs.Volume))
	b.levels.SetMuted(prefs.Muted)
	b.state.MicEnabled = prefs.MicEnabled
	if b.opts.XboxKeyMap != "" {
		prefs.XboxKeyMap = b.opts.XboxKeyMap
	}
	b.state.CtrlCapsSwapped = ctrlCapsSwapped()
	if _, mapErr := kbm.ParseKeyMap(prefs.XboxKeyMap, b.state.CtrlCapsSwapped); mapErr != nil {
		prefs.XboxKeyMap = "auto"
		err = errors.Join(err, mapErr)
	}
	b.state.XboxKeyMap = prefs.XboxKeyMap
	if b.opts.Hotkey != "" {
		prefs.ToggleHotkey = b.opts.Hotkey
	}
	if b.opts.KBMMode != "" {
		prefs.KBMMode = config.NormalizeKBMMode(b.opts.KBMMode)
	}
	if b.opts.KBMHUDSet {
		prefs.HideKBMHUD = !b.opts.KBMHUD
	}
	if b.opts.MouseSensitivity != 0 {
		prefs.MouseSensitivity = config.ClampSensitivity(b.opts.MouseSensitivity)
	}
	keys, parseErr := kbm.LoadHotkeys(prefs)
	b.state.Hotkeys = keys
	if err = errors.Join(err, parseErr); err != nil {
		b.state.KBMError = err.Error()
	}
	b.state.KBMMode, b.state.KBMHUD, b.state.MouseSensitivity = config.NormalizeKBMMode(prefs.KBMMode), !prefs.HideKBMHUD, prefs.MouseSensitivity
}

func (b *Controller) KBMEnabled() bool          { return b.State().KBMEnabled }
func (b *Controller) KBMHotkey() string         { return b.State().Hotkeys[kbm.ControlToggle].String() }
func (b *Controller) KBMMode() string           { return b.State().KBMMode }
func (b *Controller) KBMHUD() bool              { return b.State().KBMHUD }
func (b *Controller) MouseSensitivity() float64 { return b.State().MouseSensitivity }

// The tray posts to its UI thread to hide the flyout before taking focus.
func (b *Controller) OnKBMStart(fn func()) {
	b.mu.Lock()
	b.onKBMStart = fn
	b.mu.Unlock()
}

func (b *Controller) closeInput() {
	b.dropInput()
	i := &b.input
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.device != nil {
		i.device.Close()
		i.device = nil
	}
}

func (b *Controller) setInputPeer(p gamepad) {
	b.input.mu.Lock()
	b.input.peer = p
	b.input.mu.Unlock()
}

func (b *Controller) dropInput() {
	i := &b.input
	i.mu.Lock()
	changed := i.sender != nil
	err := i.release()
	i.peer = nil
	if changed {
		b.inputResult(err)
	}
	i.mu.Unlock()
	if changed {
		b.notify()
	}
}

func (b *Controller) SetKBMEnabled(on bool) error { return b.switchInput(on, false, nil) }
func (b *Controller) ToggleKBM() error            { return b.switchInput(false, true, nil) }

func (b *Controller) switchInput(on, toggle bool, reason error) error {
	i := &b.input
	i.mu.Lock()
	if toggle {
		on = i.sender == nil
	}
	var err error
	if on {
		if i.sender == nil {
			err = b.startInput()
		}
	} else {
		err = errors.Join(reason, i.release())
	}
	b.inputResult(err)
	i.mu.Unlock()
	b.notify()
	return err
}

// Called with input.mu held. Notify only after releasing both locks.
func (b *Controller) inputResult(err error) {
	active := b.input.sender != nil
	b.mu.Lock()
	changed := active != b.state.KBMActive
	b.state.KBMEnabled, b.state.KBMActive = active, active
	if active || !b.state.KBMHUD {
		b.state.LastAudioShortcut = time.Time{}
	}
	b.state.KBMError = ""
	if err != nil {
		b.state.KBMError = err.Error()
	}
	b.mu.Unlock()
	if !b.opts.Tray {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		} else if changed {
			if active {
				fmt.Printf("键鼠已接管 Xbox，按 %s 交还电脑\n", b.KBMHotkey())
			} else {
				fmt.Println("键鼠已交还电脑")
			}
		}
	}
}

func (b *Controller) startInput() error {
	i := &b.input
	if b.ctx.Err() != nil || b.State().Status != Connected || i.peer == nil {
		return errWaitForConsole
	}
	if i.device == nil || i.recording {
		return errors.New("请先设置可用的切换快捷键")
	}
	// Retry a registration that was unavailable at startup before touching
	// the remote controller. An unchanged registration is a no-op.
	state := b.State()
	if err := b.bindHotkey(kbm.ControlToggle, state.Hotkeys[kbm.ControlToggle]); err != nil {
		return err
	}
	mapping, err := kbm.ParseKeyMap(state.XboxKeyMap, state.CtrlCapsSwapped)
	if err != nil {
		return err
	}
	mode := state.KBMMode
	attach := i.peer.SetGamepadAttached
	if mode == config.KBMModeNative {
		attach = i.peer.SetNativeKBMAttached
	}
	if err := attach(true); err != nil {
		return err
	}
	w := &sender{mode: mode, events: make(chan kbm.Event, 64), stop: make(chan struct{}), done: make(chan struct{})}
	if err := i.device.StartMode(mode, state.MouseSensitivity, mapping, w.events); err != nil {
		return errors.Join(err, attach(false))
	}
	i.sender = w
	go b.sendInput(i.peer, w)
	return nil
}

func (b *Controller) sendInput(peer gamepad, w *sender) {
	err := w.run(peer, b.handleControl)
	// Release may already be joining this worker. Never wait for
	// the transition lock before signalling completion.
	close(w.done)
	if err == nil {
		return
	}
	i := &b.input
	i.mu.Lock()
	if i.sender != w {
		i.mu.Unlock()
		return
	}
	b.inputResult(errors.Join(err, i.release()))
	i.mu.Unlock()
	b.notify()
}

func (b *Controller) handleControl(act kbm.ControlAction) {
	switch act {
	case kbm.ControlVolUp:
		if b.Muted() {
			b.SetMuted(false)
		}
		b.SetVolume(b.Volume() + 0.05)
	case kbm.ControlVolDown:
		b.SetVolume(b.Volume() - 0.05)
	case kbm.ControlMute:
		b.SetMuted(!b.Muted())
	case kbm.ControlMic:
		_ = b.SetMicEnabled(!b.MicEnabled())
	}
}

func (w *sender) run(peer gamepad, onControl func(kbm.ControlAction)) error {
	for {
		select {
		case <-w.stop:
			return nil
		case ev := <-w.events:
			// Drop the backlog on release, even when both channels are ready.
			select {
			case <-w.stop:
				return nil
			default:
			}
			var err error
			switch ev.Kind {
			case kbm.EventGamepad:
				err = peer.SendGamepad(ev.Gamepad)
			case kbm.EventMouse:
				err = peer.SendMouse(ev.Mouse)
			case kbm.EventKey:
				err = peer.SendKeyboard(ev.Key)
			case kbm.EventControl:
				if onControl != nil {
					onControl(ev.Control)
				}
			}
			if err != nil {
				return err
			}
		}
	}
}

func (i *inputControl) release() error {
	w := i.sender
	if w == nil {
		return nil
	}
	i.sender = nil
	// Local release must precede any network wait. Join before neutralizing,
	// so a stale packet can never follow the final zero state.
	close(w.stop)
	err := i.device.Release()
	<-w.done
	if w.mode == config.KBMModeNative {
		// Drain any synthetic keyup / mouseup events generated during Release.
		for {
			select {
			case ev := <-w.events:
				switch ev.Kind {
				case kbm.EventKey:
					if !ev.Key.Pressed {
						err = errors.Join(err, i.peer.SendKeyboard(ev.Key))
					}
				case kbm.EventMouse:
					if ev.Mouse.Buttons == 0 {
						err = errors.Join(err, i.peer.SendMouse(ev.Mouse))
					}
				}
			default:
				return errors.Join(err, i.peer.SetNativeKBMAttached(false))
			}
		}
	}
	return errors.Join(err, i.peer.SetGamepadAttached(false))
}

// Called with input.mu held. A conflict with another app should disable
// only the affected shortcut, including when the recorder restores bindings.
func (b *Controller) bindHotkey(a kbm.ControlAction, h kbm.Hotkey) error {
	err := b.input.device.SetHotkey(a, h)
	b.mu.Lock()
	b.state.HotkeyUnavailable[a] = err != nil
	b.mu.Unlock()
	return err
}

func (b *Controller) restoreHotkeys() error {
	keys := b.State().Hotkeys
	var err error
	for a := kbm.ControlToggle; a < kbm.ControlCount; a++ {
		err = errors.Join(err, b.bindHotkey(a, keys[a]))
	}
	return err
}

func (b *Controller) SetKBMHotkey(s string) error {
	return b.SetHotkey(kbm.ControlToggle, s)
}

func (b *Controller) SetHotkey(a kbm.ControlAction, spec string) error {
	h, err := kbm.ParseHotkey(spec)
	if err != nil {
		return err
	}
	i := &b.input
	i.mu.Lock()
	if i.sender != nil {
		i.mu.Unlock()
		return errors.New("请先将键鼠交还电脑")
	}
	keys := b.State().Hotkeys
	if err = keys.Check(a, h); err != nil {
		i.mu.Unlock()
		return err
	}
	if i.device != nil {
		err = i.device.SetHotkey(a, h)
	}
	if err == nil {
		err = config.UpdateSettings(func(s *config.Settings) {
			switch a {
			case kbm.ControlToggle:
				s.ToggleHotkey = h.String()
			case kbm.ControlVolUp:
				s.VolumeUpHotkey = h.String()
			case kbm.ControlVolDown:
				s.VolumeDownHotkey = h.String()
			case kbm.ControlMute:
				s.MuteHotkey = h.String()
			case kbm.ControlMic:
				s.MicHotkey = h.String()
			}
		})
		if err != nil && i.device != nil {
			old := keys[a]
			if i.recording {
				old = kbm.Hotkey{}
			}
			err = errors.Join(err, i.device.SetHotkey(a, old))
		}
	}
	var restoreErr error
	if err == nil {
		b.mu.Lock()
		b.state.Hotkeys[a], b.state.HotkeyUnavailable[a] = h, false
		b.mu.Unlock()
		if i.recording && i.device != nil {
			restoreErr = b.restoreHotkeys()
		}
		i.recording = false
	}
	// The recorder displays its own errors until the user retries or
	// cancels. A rejected audio key must not leave a keyboard fault behind.
	if !i.recording {
		b.inputResult(errors.Join(err, restoreErr))
	}
	i.mu.Unlock()
	b.notify()
	return err
}

// Suspend all bindings while recording. Trying a key already assigned to
// the mic must never turn the mic on. Cancelling makes no disk changes.
func (b *Controller) RecordHotkey(record bool) error {
	i := &b.input
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.recording == record {
		return nil
	}
	if i.sender != nil {
		return errors.New("请先将键鼠交还电脑")
	}
	i.recording = record
	if i.device == nil {
		return nil
	}
	if !record {
		return b.restoreHotkeys()
	}
	for a := kbm.ControlToggle; a < kbm.ControlCount; a++ {
		if err := i.device.SetHotkey(a, kbm.Hotkey{}); err != nil {
			i.recording = false
			return errors.Join(err, b.restoreHotkeys())
		}
	}
	return nil
}

func (b *Controller) SetMouseSensitivity(v float64) error {
	v = config.ClampSensitivity(v)
	i := &b.input
	i.mu.Lock()
	var err error
	if i.device != nil {
		err = i.device.SetSensitivity(v)
	}
	if err == nil {
		err = config.UpdateSettings(func(s *config.Settings) { s.MouseSensitivity = v })
		if err != nil && i.device != nil {
			err = errors.Join(err, i.device.SetSensitivity(b.MouseSensitivity()))
		}
	}
	if err == nil {
		b.mu.Lock()
		b.state.MouseSensitivity = v
		b.mu.Unlock()
	}
	b.inputResult(err)
	i.mu.Unlock()
	b.notify()
	return err
}

func (b *Controller) SetKBMMode(mode string) error {
	mode = config.NormalizeKBMMode(mode)
	i := &b.input
	i.mu.Lock()
	if i.sender != nil {
		i.mu.Unlock()
		return errors.New("请先将键鼠交还电脑")
	}
	err := config.UpdateSettings(func(s *config.Settings) { s.KBMMode = mode })
	if err == nil {
		b.mu.Lock()
		b.state.KBMMode = mode
		b.mu.Unlock()
	}
	b.inputResult(err)
	i.mu.Unlock()
	b.notify()
	return err
}

func (b *Controller) SetKBMHUD(show bool) error {
	i := &b.input
	i.mu.Lock()
	err := config.UpdateSettings(func(s *config.Settings) { s.HideKBMHUD = !show })
	if err == nil {
		b.mu.Lock()
		b.state.KBMHUD = show
		b.mu.Unlock()
	}
	b.inputResult(err)
	i.mu.Unlock()
	b.notify()
	return err
}

func (b *Controller) SetXboxKeyMap(spec string) error {
	if _, err := kbm.ParseKeyMap(spec, false); err != nil {
		return err
	}
	i := &b.input
	i.mu.Lock()
	if i.sender != nil {
		i.mu.Unlock()
		return errors.New("请先将键鼠交还电脑")
	}
	err := config.UpdateSettings(func(s *config.Settings) { s.XboxKeyMap = spec })
	if err == nil {
		b.mu.Lock()
		b.state.XboxKeyMap = spec
		b.mu.Unlock()
	}
	b.inputResult(err)
	i.mu.Unlock()
	b.notify()
	return err
}
