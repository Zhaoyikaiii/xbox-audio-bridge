package bridge

import (
	"bytes"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"xboxpipe/internal/rtc"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xal"
)

func TestTraySleepAndWake(t *testing.T) {
	for _, tc := range []struct {
		name              string
		sleepErr, wakeErr error
	}{
		{"success", nil, nil},
		{"sleep unconfirmed", xal.ErrPowerUnknown, nil},
		{"still on", xal.ErrStillOn, nil},
		{"wake rejected", nil, xal.ErrPowerRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateSettings(t)
			b := New(Options{Tray: true, Reconnect: true})
			defer b.Stop()
			updates := make(chan State, 20)
			b.OnChange(func() { updates <- b.State() })
			var calls []string
			connect := func(ctx context.Context) error {
				calls = append(calls, "connect")
				b.mu.Lock()
				b.state.ConsoleID = "selected"
				b.mu.Unlock()
				b.status(Connected, nil)
				<-ctx.Done()
				calls = append(calls, "cleanup")
				return ctx.Err()
			}
			power := func(ctx context.Context, id string, wake bool) error {
				if id != "selected" || ctx.Err() != nil {
					t.Error("invalid command target or context")
				}
				if wake {
					calls = append(calls, "wake")
					return tc.wakeErr
				}
				calls = append(calls, "sleep")
				return tc.sleepErr
			}
			done := make(chan error, 1)
			go func() { done <- b.runAttempts(b.ctx, connect, power) }()
			expect := func(status Status) State {
				t.Helper()
				select {
				case s := <-updates:
					if s.Status != status {
						t.Fatalf("got %s, want %s", s.Status, status)
					}
					return s
				case <-time.After(2 * time.Second):
					t.Fatal("waiting for", status)
					return State{}
				}
			}
			expect(Connecting)
			expect(Connected)
			if b.RequestPower("wrong", false) == nil || b.RequestPower("selected", true) == nil {
				t.Fatal("invalid request accepted")
			}
			if err := b.RequestPower("selected", false); err != nil {
				t.Fatal(err)
			}
			expect(Suspending)
			if tc.sleepErr != nil {
				msg := expect(PowerFailed).LastError
				if msg == "" || tc.sleepErr == xal.ErrStillOn && msg != "睡眠未生效，主机仍开机" {
					t.Fatal("incorrect power error", msg)
				}
			} else {
				expect(Paused)
			}
			if b.RequestPower("selected", false) == nil {
				t.Fatal("sleep repeated")
			}
			if err := b.RequestPower("selected", true); err != nil {
				t.Fatal(err)
			}
			expect(Waking)
			want := []string{"connect", "sleep", "cleanup", "wake"}
			if tc.wakeErr != nil {
				expect(PowerFailed)
			} else {
				expect(Connecting)
				expect(Connected)
				want = append(want, "connect", "cleanup")
			}
			b.Stop()
			if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if !slices.Equal(calls, want) {
				t.Fatal(calls)
			}
		})
	}
}

type sleepTestPeer struct {
	gamepad
	attempts int
	rejected bool
}

func (p *sleepTestPeer) TurnOffFromMenu(ctx context.Context, report func(string)) error {
	p.attempts++
	if p.rejected {
		return errors.New("unrecognized menu")
	}
	report("turn_off_selected")
	return nil
}

func TestPowerMenuGuards(t *testing.T) {
	for _, tc := range []struct {
		name             string
		attempts, checks int
	}{
		{"confirmed", 1, 1}, {"still on", 1, 1}, {"unverified", 1, 0}, {"peer gone", 0, 1},
		{"in use", 0, 0}, {"wrong console", 0, 0}, {"canceled", 0, 0}, {"wrong state", 0, 0}, {"unknown", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := &sleepTestPeer{rejected: tc.name == "unverified"}
			b := &Controller{opts: Options{Tray: true}, state: State{Status: Suspending, ConsoleID: "selected"}, counters: &rtc.Counters{}}
			b.input.peer = p
			var prior error = xal.ErrStillOn
			switch tc.name {
			case "wrong console":
				b.state.ConsoleID = "other"
			case "wrong state":
				b.state.Status = Connected
			case "peer gone":
				b.input.peer = nil
				b.counters = nil
			case "in use":
				b.input.sender = &sender{}
			case "canceled":
				cancel()
			case "unknown":
				prior = xal.ErrPowerUnknown
			}
			checks := 0
			confirm := func(ctx context.Context, id string) error {
				if !b.State().ConfirmingPower || id != "selected" || ctx.Err() != nil {
					t.Fatal("missing confirmation state")
				}
				checks++
				if tc.name == "still on" {
					return xal.ErrStillOn
				}
				return nil
			}
			err := b.tryPowerMenu(ctx, "selected", confirm, prior)
			success := tc.name == "confirmed" || tc.name == "peer gone"
			if (err == nil) != success || p.attempts != tc.attempts || checks != tc.checks || b.State().ConfirmingPower {
				t.Fatal(err, p.attempts, checks)
			}
		})
	}
}

func TestSleepFailureKeepsStream(t *testing.T) {
	isolateSettings(t)
	var logs bytes.Buffer
	b := New(Options{Tray: true, Reconnect: true, Diagnostics: log.New(&logs, "", 0)})
	defer b.Stop()
	updates := make(chan State, 16)
	b.OnChange(func() { updates <- b.State() })
	var sessions, commands atomic.Int32
	streamClosed := make(chan struct{})
	connected := func(ctx context.Context) error {
		sessions.Add(1)
		b.mu.Lock()
		b.state.ConsoleID = "selected"
		b.counters = &rtc.Counters{}
		b.mu.Unlock()
		b.status(Connected, nil)
		<-ctx.Done()
		b.mu.Lock()
		b.counters = nil
		b.mu.Unlock()
		close(streamClosed)
		return ctx.Err()
	}
	submit, proceed := make(chan struct{}), make(chan struct{})
	power := func(ctx context.Context, id string, wake bool) error {
		if wake || id != "selected" || commands.Add(1) != 1 {
			t.Error("unexpected command")
		}
		close(submit)
		select {
		case <-proceed:
		case <-ctx.Done():
			return ctx.Err()
		}
		return &xal.PowerError{Stage: "command", Err: errors.Join(&transport.StatusError{Code: 500, Endpoint: "private"}, xal.ErrStillOn)}
	}
	done := make(chan error, 1)
	go func() { done <- b.runAttempts(b.ctx, connected, power) }()
	wait := func(s Status) State {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case v := <-updates:
				if v.Status == s {
					return v
				}
			case <-deadline:
				t.Fatal("waiting for", s)
			}
		}
	}
	wait(Connected)
	if err := b.RequestPower("selected", false); err != nil {
		t.Fatal(err)
	}
	wait(Suspending)
	select {
	case <-submit:
	case <-time.After(time.Second):
		t.Fatal("no command")
	}
	if b.RequestPower("selected", false) == nil {
		t.Fatal("second request accepted while pending")
	}
	close(proceed)
	s := wait(Connected)
	if !strings.Contains(s.LastError, "500") || !strings.Contains(s.LastError, "仍开机") || sessions.Load() != 1 || commands.Load() != 1 {
		t.Fatal(s.LastError, sessions.Load(), commands.Load())
	}
	select {
	case <-streamClosed:
		t.Fatal("working stream was torn down")
	default:
	}
	b.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown blocked")
	}
	if text := logs.String(); !strings.Contains(text, "stage=command") || !strings.Contains(text, "HTTP 500") || strings.Contains(text, "private") || strings.Contains(text, "selected") {
		t.Fatal(text)
	}
}

func TestSleepWaitsForConfirmationAfterPeerExit(t *testing.T) {
	for _, outcome := range []error{nil, xal.ErrPowerUnknown} {
		isolateSettings(t)
		b := New(Options{Tray: true, Reconnect: true})
		peerGone := make(chan struct{})
		closing := make(chan struct{})
		status := make(chan Status, 16)
		b.OnChange(func() { status <- b.State().Status })
		sessions := 0
		connect := func(ctx context.Context) error {
			sessions++
			b.mu.Lock()
			b.state.ConsoleID = "selected"
			b.counters = &rtc.Counters{}
			b.mu.Unlock()
			b.status(Connected, nil)
			select {
			case <-closing:
			case <-ctx.Done():
				t.Error("peer canceled before power request")
			}
			b.mu.Lock()
			b.counters = nil
			b.mu.Unlock()
			close(peerGone)
			return rtc.ErrConsoleDisconnected
		}
		power := func(ctx context.Context, id string, wake bool) error {
			close(closing)
			select {
			case <-peerGone:
			case <-time.After(time.Second):
				t.Error("peer failed to close")
			}
			if ctx.Err() != nil || wake || id != "selected" {
				t.Error("lost pending request after peer exit")
			}
			return outcome
		}
		done := make(chan error, 1)
		go func() { done <- b.runAttempts(b.ctx, connect, power) }()
		expect := func(want Status) {
			t.Helper()
			select {
			case got := <-status:
				if got != want {
					t.Fatalf("got %s, want %s", got, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("waiting for", want)
			}
		}
		expect(Connecting)
		expect(Connected)
		if err := b.RequestPower("selected", false); err != nil {
			t.Fatal(err)
		}
		expect(Suspending)
		if outcome == nil {
			expect(Paused)
		} else {
			expect(PowerFailed)
		}
		b.Stop()
		if err := <-done; err != nil || sessions != 1 {
			t.Fatal(err, sessions)
		}
	}
}
