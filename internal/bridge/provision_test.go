package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"xboxpipe/internal/xhome"
)

func TestTrayProvision(t *testing.T) {
	for _, tc := range []struct {
		name                string
		power, state, check string
		wantPlays           int
		wantErr             error
	}{
		{"warm stall", "On", "Provisioning", "On", 2, nil},
		{"empty polls", "On", "", "On", 2, nil},
		{"server failure", "On", "Failed", "On", 2, nil},
		{"cold boot", "ConnectedStandby", "Provisioning", "", 1, nil},
		{"queued", "On", "WaitingForResources", "", 1, nil},
		{"disabled retry", "On", "Provisioning", "", 1, nil},
		{"sleep during setup", "On", "Provisioning", "ConnectedStandby", 1, errStreamUnavailable},
		{"unavailable status", "On", "Provisioning", "error", 1, errStreamUnavailable},
		{"other console", "On", "Provisioning", "missing", 1, errStreamUnavailable},
		{"cleanup failure", "On", "Provisioning", "", 1, errStreamUnavailable},
		{"retry failed", "On", "Failed", "On", 2, errStreamUnavailable},
		{"retry service error", "On", "Failed", "On", 2, errStreamUnavailable},
		{"retry stalled", "On", "Provisioning", "On", 2, errStreamUnavailable},
		{"cancel", "On", "Provisioning", "", 1, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				b := &Controller{opts: Options{Tray: true, Reconnect: tc.name != "disabled retry"}}
				start := time.Now()
				plays, deletes, checks := 0, 0, 0
				var progress time.Duration
				b.OnChange(func() {
					s := b.State()
					if s.Status == Preparing {
						progress = s.StreamWait
						if s.ConsoleStatus.Power != tc.power {
							t.Fatal("wrong power state", s.ConsoleStatus.Power)
						}
						if tc.name == "cancel" && progress >= 5*time.Second {
							cancel()
						}
					}
				})
				transport := fakeHTTP(func(r *http.Request) (*http.Response, error) {
					code, body := 200, ""
					switch r.Method + " " + r.URL.Path {
					case "POST /v5/sessions/home/play":
						plays++
						if plays > tc.wantPlays || (plays == 2 && (deletes != 1 || checks != 1)) {
							t.Fatalf("unexpected play %d, cleanup=%d checks=%d", plays, deletes, checks)
						}
						body = fmt.Sprintf(`{"sessionId":"%d","state":"Provisioning"}`, plays)
						if plays == 2 && tc.name == "retry service error" {
							code = 503
						}
					case "GET /v5/sessions/home/1/state":
						state := tc.state
						if time.Since(start) >= 32*time.Second {
							state = "Provisioned"
						}
						body = fmt.Sprintf(`{"state":%q}`, state)
					case "DELETE /v5/sessions/home/1", "DELETE /v5/sessions/home/2":
						deletes++
						if tc.name == "cleanup failure" {
							code = 503
						}
					case "GET /v6/servers/home":
						checks++
						if deletes != 1 || tc.check == "" {
							t.Fatal("unexpected power check")
						}
						body = `{"results":[{"serverId":"other","powerState":"On"}]}`
						if tc.check == "error" {
							code = 503
						} else if tc.check != "missing" {
							body = fmt.Sprintf(`{"results":[{"serverId":"box","powerState":%q}]}`, tc.check)
						}
					case "GET /v5/sessions/home/2/state":
						body = `{"state":"Provisioned"}`
						if tc.name == "retry failed" {
							body = `{"state":"Failed"}`
						} else if tc.name == "retry stalled" {
							body = `{"state":"Provisioning"}`
						}
					default:
						t.Fatal("unexpected request", r.Method, r.URL.Path)
					}
					return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				conn := &connection{console: xhome.Console{ID: "box", Power: tc.power}, service: &xhome.Client{
					HTTP: &http.Client{Transport: transport}, Base: "https://example.invalid",
					Bearer: func(context.Context, bool) (string, error) { return "test", nil },
				}}
				session, err := b.prepareStream(ctx, conn)
				if !errors.Is(err, tc.wantErr) || (session != nil) != (err == nil) || plays != tc.wantPlays {
					t.Fatalf("plays=%d deletes=%d checks=%d error=%v", plays, deletes, checks, err)
				}
				if tc.name == "warm stall" && (progress != 19*time.Second || time.Since(start) != 20500*time.Millisecond || b.State().Status != Reconnecting) {
					t.Fatalf("progress=%s elapsed=%s status=%s", progress, time.Since(start), b.State().Status)
				}
				if errors.Is(err, errStreamUnavailable) {
					if retry, _ := b.retrySession(err, false); retry {
						t.Fatal("unbounded outer retry")
					}
				}
			})
		})
	}
}
