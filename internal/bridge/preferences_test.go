package bridge

import (
	"math"
	"testing"
	"time"

	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
)

func TestAudioAndInputPreferences(t *testing.T) {
	isolateSettings(t)
	b := New(Options{Tray: true})
	defer b.Stop()
	if b.Volume() != 1 || b.MicEnabled() || b.Muted() {
		t.Fatal("unexpected defaults", b.State())
	}
	if err := b.SetKBMHotkey("Ctrl+Q"); err != nil {
		t.Fatal(err)
	}
	b.SetVolume(.10)
	b.SetMuted(true)
	if err := b.SetMicEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := b.SetXboxKeyMap("swap"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetMouseSensitivity(1.5); err != nil {
		t.Fatal(err)
	}
	// Changes made while disconnected are saved without waiting for exit.
	deadline := time.Now().Add(3 * time.Second)
	for {
		s, err := config.LoadSettings()
		if err != nil {
			t.Fatal(err)
		}
		if s.Volume == .10 && s.Muted && s.MicEnabled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("autosave failed", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := b.SetKBMHUD(false); err != nil {
		t.Fatal(err)
	}
	b.Stop()
	opts, err := Parse(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	next := New(opts)
	defer next.Stop()
	s := next.State()
	if math.Abs(s.Volume-.1) > 1e-6 || !s.MicEnabled || s.MicActive || !s.Muted || s.KBMActive || s.KBMHUD || s.MouseSensitivity != 1.5 || next.KBMHotkey() != "Ctrl+Q" || s.XboxKeyMap != "swap" {
		t.Fatal(s)
	}
	dev := &fakeInput{}
	next.input.device = dev
	next.setInputPeer(dev)
	next.status(Connected, nil)
	if err := next.ToggleKBM(); err != nil || dev.mapping[kbm.CapsLock] != kbm.LeftCtrl {
		t.Fatal("capture mapping", err)
	}
	if next.SetXboxKeyMap("windows") == nil {
		t.Fatal("changed mapping with keys held")
	}
	next.SetVolume(0)
	next.SetMuted(false)
	if err := next.SetMicEnabled(false); err != nil {
		t.Fatal(err)
	}
	next.Stop() // Must not lose the last slider event or mic toggle.
	last := New(Options{})
	defer last.Stop()
	if last.Volume() != 0 || last.MicEnabled() || last.Muted() || last.KBMHotkey() != "Ctrl+Q" || last.State().XboxKeyMap != "swap" {
		t.Fatal(last.State())
	}
}

func TestAudioFlagOverrides(t *testing.T) {
	isolateSettings(t)
	if err := config.UpdateSettings(func(s *config.Settings) {
		s.Volume, s.MicEnabled = .1, true
	}); err != nil {
		t.Fatal(err)
	}
	for _, volume := range []string{"0", "1"} {
		opts, err := Parse([]string{"--volume=" + volume, "--mic=false"}, true)
		if err != nil {
			t.Fatal(err)
		}
		b := New(opts)
		if b.Volume() != opts.Volume || b.MicEnabled() {
			t.Fatal(b.State())
		}
		b.Stop()
	}
	if keyboardMouseAvailable {
		if _, err := Parse([]string{"--xbox-keymap=oops"}, true); err == nil {
			t.Fatal("accepted unknown mapping")
		}
	}
}

func TestHotkeyRecordingAndPersistence(t *testing.T) {
	isolateSettings(t)
	b := New(Options{Tray: true})
	defer b.Stop()
	d := &fakeInput{reserved: 'Q'}
	b.input.device = d
	if err := b.restoreHotkeys(); err != nil {
		t.Fatal(err)
	}
	want := b.State().Hotkeys
	for a, spec := range map[kbm.ControlAction]string{
		kbm.ControlToggle: "F7", kbm.ControlVolUp: "F8", kbm.ControlVolDown: "F9",
		kbm.ControlMute: "Shift+F10", kbm.ControlMic: "Ctrl+J",
	} {
		if err := b.RecordHotkey(true); err != nil || d.bindings != (kbm.Hotkeys{}) {
			t.Fatal("global bindings still active during recording", err, d.bindings)
		}
		if err := b.SetHotkey(a, spec); err != nil {
			t.Fatal(err)
		}
		want[a], _ = kbm.ParseHotkey(spec)
		if b.State().Hotkeys != want || d.bindings != want {
			t.Fatal("lost another binding", b.State(), d.bindings)
		}
	}
	for _, bad := range []string{"Ctrl+J", "Ctrl+Q", "Ctrl+Shift+Esc", "RightCtrl", "A"} {
		if b.SetHotkey(kbm.ControlMute, bad) == nil || d.bindings != want || b.State().Hotkeys != want {
			t.Fatal("accepted conflict or lost binding", bad)
		}
	}
	if err := b.RecordHotkey(true); err != nil {
		t.Fatal(err)
	}
	if b.SetHotkey(kbm.ControlToggle, "F9") == nil || d.bindings != (kbm.Hotkeys{}) {
		t.Fatal("conflict should leave recorder active")
	}
	if err := b.RecordHotkey(false); err != nil || d.bindings != want {
		t.Fatal("cancel did not restore bindings", err)
	}
	b.handleControl(kbm.ControlMute)
	b.handleControl(kbm.ControlMic)
	b.handleControl(kbm.ControlVolDown)
	if !b.MicEnabled() || !b.Muted() || math.Abs(b.Volume()-.95) > .0001 || b.KBMEnabled() {
		t.Fatal("independent controls while not captured", b.State())
	}
	b.handleControl(kbm.ControlVolUp)
	b.Stop()
	other := New(Options{Tray: true})
	defer other.Stop()
	if other.State().Hotkeys != want || !other.MicEnabled() || other.Muted() || other.Volume() != 1 {
		t.Fatal("audio autosave overwrote bindings", other.State())
	}
}

func TestLegacyToggleKeepsPriority(t *testing.T) {
	isolateSettings(t)
	if err := config.SaveSettings(config.Settings{ToggleHotkey: "Ctrl+Alt+V"}); err != nil {
		t.Fatal(err)
	}
	b := New(Options{Tray: true})
	defer b.Stop()
	if b.KBMHotkey() != "Ctrl+Alt+V" || b.State().Hotkeys[kbm.ControlMic].VK != 0 || b.State().KBMError == "" {
		t.Fatal("legacy toggle lost or duplicated", b.State())
	}
	d := &fakeInput{reserved: 'M'}
	b.input.device = d
	if b.restoreHotkeys() == nil || !b.State().HotkeyUnavailable[kbm.ControlMute] || d.bindings[kbm.ControlVolDown].VK == 0 || d.bindings[kbm.ControlToggle].VK != 'V' {
		t.Fatal("one unavailable shortcut must not disable the others", b.State())
	}
	if err := b.SetHotkey(kbm.ControlMute, "F10"); err != nil || b.State().HotkeyUnavailable[kbm.ControlMute] {
		t.Fatal("failed to recover unavailable shortcut", err)
	}
}
