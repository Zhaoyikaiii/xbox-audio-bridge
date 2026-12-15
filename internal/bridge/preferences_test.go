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
	if math.Abs(s.Volume-.1) > 1e-6 || !s.MicEnabled || s.MicActive || !s.Muted || s.KBMActive || s.KBMHUD || s.MouseSensitivity != 1.5 || s.KBMHotkey != "Ctrl+Q" || s.XboxKeyMap != "swap" {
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
