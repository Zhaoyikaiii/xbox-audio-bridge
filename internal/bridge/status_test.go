package bridge

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"xboxpipe/internal/xal"
)

func TestPanelStatusRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Controller{panelWake: make(chan struct{}, 1), state: State{Status: Connected}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		reads := 0
		go b.watchConsole(ctx, func(ctx context.Context) (xal.ConsoleStatus, error) {
			reads++
			if reads == 2 {
				return xal.ConsoleStatus{}, errors.New("offline")
			}
			return xal.ConsoleStatus{Power: "On"}, nil
		})
		synctest.Wait()
		if reads != 0 {
			t.Fatal("polled a hidden flyout")
		}
		b.SetPanelOpen(true)
		synctest.Wait()
		if reads != 1 || b.State().ConsoleStatus.Power != "On" {
			t.Fatal("missing initial reading")
		}
		b.SetPanelOpen(false)
		synctest.Wait()
		b.SetPanelOpen(true)
		synctest.Wait()
		if reads != 1 {
			t.Fatal("reopening bypassed cache")
		}
		time.Sleep(31 * time.Second)
		synctest.Wait()
		s := b.State()
		if reads != 2 || !s.StatusUnavailable || s.ConsoleStatus.Power != "" || s.Status != Connected || s.LastError != "" {
			t.Fatal("failed status request changed session or kept stale data", s)
		}
		b.SetPanelOpen(false)
		synctest.Wait()
		time.Sleep(time.Minute)
		synctest.Wait()
		if reads != 2 {
			t.Fatal("still polling while hidden")
		}
		b.SetPanelOpen(true)
		synctest.Wait()
		if reads != 3 || b.State().StatusUnavailable {
			t.Fatal("failed to recover")
		}
	})
}

func TestSessionEndsDuringStatusRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Controller{panelOpen: true, state: State{Status: Connected}}
		ctx, cancel := context.WithCancel(t.Context())
		go b.watchConsole(ctx, func(ctx context.Context) (xal.ConsoleStatus, error) {
			<-ctx.Done()
			return xal.ConsoleStatus{Power: "On"}, nil
		})
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !b.State().StatusChecked.IsZero() {
			t.Fatal("late read was published after shutdown")
		}
	})
}
