package bridge

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xboxpipe/internal/audio"
)

func isolateSettings(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
}

func TestController(t *testing.T) {
	isolateSettings(t)
	opts, err := Parse(nil, true)
	if err != nil || opts.Mic || !opts.Reconnect || opts.Volume != 1 || opts.Buffer != 30 {
		t.Fatal(opts, err)
	}
	b := New(opts)
	defer b.Stop()
	var count atomic.Int32
	b.OnChange(func() { _ = b.State(); count.Add(1) })
	if b.MicEnabled() || b.Muted() || b.State().Status != Idle {
		t.Fatal("unexpected initial state")
	}
	b.SetVolume(2.5)
	if b.Volume() != 2 {
		t.Fatal("upper clamp")
	}
	b.SetVolume(-1)
	if b.Volume() != 0 {
		t.Fatal("lower clamp")
	}
	b.SetVolume(1.25)
	b.SetVolume(math.NaN())
	b.SetMuted(true)
	if !b.Muted() || b.State().Volume != 1.25 {
		t.Fatal(b.State())
	}
	b.SetMuted(false)
	if err = b.SetMicEnabled(true); err != nil || !b.MicEnabled() || b.State().MicActive {
		t.Fatal("mic request must not imply live capture")
	}
	if err = b.SetMicEnabled(false); err != nil || b.MicEnabled() {
		t.Fatal("mic off")
	}
	b.micFailure(1, "obsolete")
	if count.Load() != 7 || b.State().MicError != "" {
		t.Fatal(count.Load(), b.State())
	}
	b.SetMicEnabled(true)
	b.micFailure(3, "denied")
	if b.MicEnabled() || b.State().MicError != "denied" {
		t.Fatal(b.State())
	}
	b.OnChange(nil)
	b.SetMuted(true)
	if count.Load() != 9 {
		t.Fatal("listener still installed")
	}
}

func TestVoiceFlags(t *testing.T) {
	for _, tray := range []bool{false, true} {
		o, err := Parse([]string{"--mic-device", "1", "--device", "Speakers", "--volume", "0.6", "--console", "my xbox", "--buffer-ms", "25", "--proxy", "http://localhost:1234", "--reconnect=false"}, tray)
		if err != nil || o.Mic || o.MicDevice != "1" || o.Device != "Speakers" || o.Volume != .6 || o.Buffer != 25 || o.Console != "my xbox" || o.Proxy != "http://localhost:1234" || o.Reconnect {
			t.Fatal(o, err)
		}
		o, err = Parse([]string{"--mic"}, tray)
		if err != nil || !o.Mic {
			t.Fatal(o, err)
		}
	}
}

func TestControllerDevices(t *testing.T) {
	isolateSettings(t)
	b := New(Options{})
	defer b.Stop()
	if ds, err := audio.Devices(); err == nil && len(ds) > 0 {
		if err = b.SetOutputDevice(ds[0].ID); err != nil || b.OutputDevice() != ds[0].ID || b.State().OutputName != ds[0].Name {
			t.Fatal(err)
		}
	}
	if ds, err := audio.InputDevices(); err == nil && len(ds) > 0 {
		if err = b.SetMicDevice(ds[0].ID); err != nil || b.MicDevice() != ds[0].ID || b.MicEnabled() {
			t.Fatal(err)
		}
	}
}

func TestTrayLocalControlsStayIdle(t *testing.T) {
	isolateSettings(t)
	b := New(Options{Tray: true, Console: "test", Reconnect: true, Proxy: "!"})
	defer b.Stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	var once sync.Once
	b.OnChange(func() {
		if status := b.State().Status; status != Idle {
			t.Errorf("unexpected tray status %q", status)
		}
		once.Do(func() { close(ready) })
	})
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("tray did not start")
	}
	b.SetPanelOpen(true)
	b.SetMuted(true)
	if err := b.SetMicEnabled(true); err != nil {
		t.Fatal(err)
	}
	b.SetPanelOpen(false)
	if s := b.State(); !s.MicEnabled || !s.Muted || s.MicActive || s.CanWake() {
		t.Fatal("unexpected device state while idle", s)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("idle tray did not stop")
	}
}

func TestControllerReconnectStop(t *testing.T) {
	isolateSettings(t)
	// Invalid proxy keeps this test entirely offline.
	b := New(Options{Tray: true, Proxy: "!"})
	defer b.Stop()
	states := make(chan Status, 10)
	b.OnChange(func() { states <- b.State().Status })
	done := make(chan error, 1)
	go func() { done <- b.Run(context.Background()) }()
	await := func(expected Status) {
		t.Helper()
		select {
		case got := <-states:
			if got != expected {
				t.Fatal(got, expected)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("state timeout", expected)
		}
	}
	await(Idle)
	b.Reconnect()
	await(Connecting)
	await(Error)
	b.Reconnect()
	await(Connecting)
	await(Error)
	b.Stop()
	await(Disconnected)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentControls(t *testing.T) {
	isolateSettings(t)
	b := New(Options{})
	defer b.Stop()
	var wg sync.WaitGroup
	for j := range 8 {
		wg.Go(func() {
			for i := range 100 {
				b.SetMuted(i%2 == 0)
				b.SetVolume(float64(j) / 3)
				b.SetMicEnabled(i%2 != 0)
				s := b.State()
				if s.Volume < 0 || s.Volume > 2 {
					t.Error(s.Volume)
				}
			}
		})
	}
	wg.Wait()
}
