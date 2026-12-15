package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"xboxpipe/internal/audio"
	"xboxpipe/internal/rtc"
	"xboxpipe/internal/xhome"
)

func TestConsoleSelection(t *testing.T) {
	list := []xhome.Console{{ID: "123", Name: "Box"}, {ID: "456", Name: "box"}}
	if _, err := choose(list, "box", ""); err == nil {
		t.Fatal("ambiguous name")
	}
	for _, q := range []struct{ name, last, want string }{{"", "456", "456"}, {"123", "456", "123"}} {
		got, err := choose(list, q.name, q.last)
		if err != nil || got.ID != q.want {
			t.Fatal(got, err)
		}
	}
	if got, err := choose(list[:1], "", "456"); err != nil || got.ID != "123" {
		t.Fatal("single console")
	}
}

func TestCancelDeletesSession(t *testing.T) {
	if ds, err := audio.Devices(); err != nil || len(ds) == 0 {
		t.Skip("no output")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var deleted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v5/sessions/home/play":
			cancel() // Simulates Ctrl+C while waiting for the session ID.
			fmt.Fprint(w, `{"sessionId":"known","state":"Provisioning"}`)
		case "DELETE /v5/sessions/home/known":
			deleted.Store(true)
			w.WriteHeader(204)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	b := New(Options{Buffer: 30})
	defer b.Stop()
	conn := &connection{service: &xhome.Client{HTTP: srv.Client(), Base: srv.URL, Bearer: func(context.Context, bool) (string, error) { return "test", nil }}, console: xhome.Console{ID: "123", Name: "Mock Xbox"}}
	if err := b.session(ctx, conn); err == nil || !deleted.Load() {
		t.Fatalf("delete=%v err=%v", deleted.Load(), err)
	}
}

func TestIsConsoleEnded(t *testing.T) {
	if !isConsoleEnded(rtc.ErrConsoleDisconnected) {
		t.Fatal("expected ErrConsoleDisconnected to skip reconnect")
	}
	if !isConsoleEnded(fmt.Errorf("keepalive: %w", xhome.ErrSessionEnded)) {
		t.Fatal("expected ErrSessionEnded to skip reconnect")
	}
	if isConsoleEnded(errors.New("temporary udp drop")) {
		t.Fatal("ordinary network error should still allow reconnect")
	}
}

func TestNetworkRTTRefresh(t *testing.T) {
	b := &Controller{state: State{KBMHUD: true}}
	var updates []time.Duration
	b.OnChange(func() { updates = append(updates, b.State().NetworkRTT) })
	b.updateNetworkRTT(time.Millisecond)
	if len(updates) != 0 || b.State().NetworkRTT != time.Millisecond {
		t.Fatal("hidden HUD should cache the sample without a refresh")
	}
	b.state.KBMActive = true
	b.updateNetworkRTT(3 * time.Millisecond)
	b.updateNetworkRTT(3 * time.Millisecond)
	b.updateNetworkRTT(0)
	b.state.KBMHUD = false
	b.updateNetworkRTT(time.Millisecond)
	if len(updates) != 2 || updates[0] != 3*time.Millisecond || updates[1] != 0 {
		t.Fatal(updates)
	}
}
