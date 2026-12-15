package bridge

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"xboxpipe/internal/xal"
)

func TestTraySleepAndWake(t *testing.T) {
	for _, tc := range []struct {
		name              string
		sleepErr, wakeErr error
	}{
		{"success", nil, nil},
		{"sleep unconfirmed", xal.ErrPowerUnknown, nil},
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
				if expect(PowerFailed).LastError == "" {
					t.Fatal("missing power error")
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
			want := []string{"connect", "cleanup", "sleep", "wake"}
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
