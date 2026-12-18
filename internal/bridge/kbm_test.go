package bridge

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
	"xboxpipe/internal/rtc"
)

type fakeInput struct {
	calls               []string
	events              chan<- kbm.Event
	mode                string
	mapping             kbm.KeyMap
	bindings            kbm.Hotkeys
	reserved            uint32
	sensitivity         float64
	failStart, failSend bool
}

func (d *fakeInput) SetHotkey(a kbm.ControlAction, h kbm.Hotkey) error {
	if d.reserved != 0 && h.VK == d.reserved {
		return errors.New("reserved")
	}
	d.bindings[a] = h
	return nil
}
func (d *fakeInput) SetSensitivity(v float64) error { d.sensitivity = v; return nil }
func (d *fakeInput) StartMode(mode string, v float64, mapping kbm.KeyMap, events chan<- kbm.Event) error {
	d.calls = append(d.calls, "start")
	if d.failStart {
		return errors.New("hook failed")
	}
	d.mode = mode
	d.mapping = mapping
	d.events = events
	return nil
}
func (d *fakeInput) Release() error { d.calls = append(d.calls, "release"); return nil }
func (d *fakeInput) Close()         {}
func (d *fakeInput) SetGamepadAttached(on bool) error {
	if on {
		d.calls = append(d.calls, "attach")
	} else {
		d.calls = append(d.calls, "detach")
	}
	return nil
}
func (d *fakeInput) SetNativeKBMAttached(on bool) error {
	if on {
		d.calls = append(d.calls, "attach")
	} else {
		d.calls = append(d.calls, "detach")
	}
	return nil
}
func (d *fakeInput) SendGamepad(s rtc.GamepadState) error {
	if d.failSend {
		return errors.New("send failed")
	}
	return nil
}
func (d *fakeInput) SendMouse(m rtc.MouseState) error {
	if d.failSend {
		return errors.New("send failed")
	}
	return nil
}
func (d *fakeInput) SendKeyboard(k rtc.KeyEvent) error {
	if d.failSend {
		return errors.New("send failed")
	}
	return nil
}

type stalledInput struct {
	fakeInput
	extra                      bool
	sending, released, unblock chan struct{}
}

func (d *stalledInput) SendKeyboard(k rtc.KeyEvent) error {
	if k.KeyCode != 'W' {
		d.extra = true
		return errors.New("unexpected queued input after release")
	}
	close(d.sending)
	<-d.unblock
	return nil
}
func (d *stalledInput) SendGamepad(s rtc.GamepadState) error {
	if s.Buttons != rtc.A {
		d.extra = true
		return errors.New("unexpected queued input after release")
	}
	close(d.sending)
	<-d.unblock
	return nil
}
func (d *stalledInput) Release() error {
	close(d.released)
	return d.fakeInput.Release()
}

func TestReleasePrecedesNetworkWait(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	d := &stalledInput{sending: make(chan struct{}), released: make(chan struct{}), unblock: make(chan struct{})}
	b := New(Options{Tray: true})
	b.input.device = d
	b.setInputPeer(d)
	b.status(Connected, nil)
	if err := b.ToggleKBM(); err != nil {
		t.Fatal(err)
	}
	d.events <- kbm.Event{Kind: kbm.EventKey, Key: rtc.KeyEvent{Pressed: true, KeyCode: 'W'}}
	select {
	case <-d.sending:
	case <-time.After(time.Second):
		close(d.unblock)
		t.Fatal("sender timeout")
	}
	d.events <- kbm.Event{Kind: kbm.EventKey, Key: rtc.KeyEvent{Pressed: true, KeyCode: 'A'}}
	done := make(chan struct{})
	go func() { b.Stop(); close(done) }()
	select {
	case <-d.released:
	case <-time.After(time.Second):
		close(d.unblock)
		t.Fatal("still intercepting input while network blocked")
	}
	close(d.unblock)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop timeout")
	}
	if d.extra || !slices.Equal(d.calls, []string{"attach", "start", "release", "detach"}) {
		t.Fatal(d.calls)
	}
}

func TestKBMTransitions(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	b := New(Options{Tray: true})
	d := new(fakeInput)
	b.input.device = d
	defer b.Stop()
	if err := b.ToggleKBM(); err == nil || err.Error() != "等待主机连接后才可开启键鼠控制" || err.Error() != b.State().KBMError || b.KBMEnabled() || len(d.calls) != 0 {
		t.Fatal(err, b.State())
	}
	b.status(Connected, nil)
	b.setInputPeer(d)
	if err := b.ToggleKBM(); err != nil || !b.KBMEnabled() || !b.State().KBMActive {
		t.Fatal(err, b.State())
	}
	b.dropInput()
	if b.KBMEnabled() || b.State().KBMActive || !slices.Equal(d.calls, []string{"attach", "start", "release", "detach"}) {
		t.Fatal(b.State(), d.calls)
	}
	if b.SetKBMEnabled(true) == nil {
		t.Fatal("stale peer")
	}
	b.setInputPeer(d)
	if b.KBMEnabled() {
		t.Fatal("recaptured on reconnect")
	}
	d.failStart = true
	d.calls = nil
	if b.ToggleKBM() == nil || b.KBMEnabled() || !slices.Equal(d.calls, []string{"attach", "start", "detach"}) {
		t.Fatal("hook rollback", d.calls)
	}
	d.failStart = false
	d.failSend = true
	if err := b.ToggleKBM(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{}, 1)
	b.OnChange(func() { signal(done) })
	d.events <- kbm.Event{Kind: kbm.EventKey, Key: rtc.KeyEvent{Pressed: true, KeyCode: 'W'}}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("send failure timeout")
	}
	if b.KBMEnabled() || b.State().KBMError != "send failed" {
		t.Fatal(b.State())
	}
	if err := b.ToggleKBM(); err != nil {
		t.Fatal(err)
	}
	b.Stop()
	if b.State().KBMActive || b.ToggleKBM() == nil {
		t.Fatal("Stop", b.State())
	}
}

func TestKBMPreferences(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	b := New(Options{Tray: true})
	defer b.Stop()
	d := &fakeInput{reserved: 'Q'}
	b.input.device = d
	if b.KBMHotkey() != "Ctrl+Alt+X" || b.MouseSensitivity() != 1 {
		t.Fatal(b.State())
	}
	if err := b.SetKBMHotkey(" alt + z "); err != nil || d.bindings[kbm.ControlToggle].String() != "Alt+Z" {
		t.Fatal(err, d.bindings)
	}
	if b.SetKBMHotkey("A") == nil || b.SetKBMHotkey("Ctrl+Q") == nil || b.KBMHotkey() != "Alt+Z" {
		t.Fatal("invalid/conflict")
	}
	if err := b.RecordHotkey(true); err != nil || d.bindings != (kbm.Hotkeys{}) {
		t.Fatal(err)
	}
	if err := b.RecordHotkey(false); err != nil || d.bindings[kbm.ControlToggle].String() != "Alt+Z" {
		t.Fatal(err)
	}
	if err := b.SetMouseSensitivity(4); err != nil || d.sensitivity != 3 {
		t.Fatal(err)
	}
	other := New(Options{})
	defer other.Stop()
	if other.KBMHotkey() != "Alt+Z" || other.MouseSensitivity() != 3 {
		t.Fatal(other.State())
	}
	for _, args := range [][]string{{"--hotkey=A"}, {"--mouse-sens=NaN"}, {"--hotkey="}} {
		if _, err := Parse(args, false); err == nil {
			t.Fatal(args)
		}
	}
	if !keyboardMouseAvailable {
		return
	}
	o, err := Parse([]string{"--hotkey=ctrl+shift+f22", "--mouse-sens=0"}, true)
	if err != nil || o.Hotkey != "Ctrl+Shift+F22" || math.Abs(o.MouseSensitivity-.2) > 1e-6 {
		t.Fatal(o, err)
	}
	cli := New(o)
	defer cli.Stop()
	cli.openInput()
	defer cli.closeInput()
	if s, err := config.LoadSettings(); err != nil || s.ToggleHotkey != o.Hotkey || s.MouseSensitivity != o.MouseSensitivity {
		t.Fatal(s, err, cli.State())
	}
}
