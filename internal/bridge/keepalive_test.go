package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"xboxpipe/internal/rtc"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xhome"
)

type fakeHTTP func(*http.Request) (*http.Response, error)

func (f fakeHTTP) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestKeepaliveRecovery(t *testing.T) {
	for _, tc := range []struct {
		name       string
		responses  []int
		refreshErr error
		want       string
		renew      bool
		recovered  bool
	}{
		{"bad request", []int{400, 400}, nil, "HTTP 400", true, false},
		{"refreshed but rejected", []int{401, 401, 401, 401}, nil, "HTTP 401", true, false},
		{"forbidden", []int{403, 403}, nil, "HTTP 403", true, false},
		{"recovered", []int{503, 204, 403, 403}, nil, "HTTP 403", true, true},
		{"refresh denied", []int{401, 401}, &transport.StatusError{Code: 400, Endpoint: "secret-login"}, "HTTP 400", false, false},
		{"ended", []int{200}, nil, "session_ended", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := 0
				client := xhome.Client{Base: "https://secret-host.example", Bearer: func(_ context.Context, force bool) (string, error) {
					if force {
						return "secret-token", tc.refreshErr
					}
					return "secret-token", nil
				}}
				client.HTTP = &http.Client{Transport: fakeHTTP(func(r *http.Request) (*http.Response, error) {
					code, body := 200, `{"sessionId":"secret-id"}`
					if strings.HasSuffix(r.URL.Path, "/keepalive") {
						if n >= len(tc.responses) {
							t.Fatal("unexpected extra keepalive")
						}
						code, body = tc.responses[n], `{"code":"SessionNotActive","message":"secret-body"}`
						if code == 204 {
							body = ""
						}
						n++
					}
					return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
				s, err := client.Start(t.Context(), "secret-console")
				if err != nil {
					t.Fatal(err)
				}
				var buf bytes.Buffer
				b := &Controller{opts: Options{Reconnect: true, Diagnostics: log.New(&buf, "", 0)}}
				err = b.keepalive(t.Context(), s)
				if n != len(tc.responses) || result(err) != tc.want {
					t.Fatalf("requests=%d error=%v", n, err)
				}
				for _, renewed := range []bool{false, true} {
					retry, resolve := b.retrySession(err, renewed)
					want := tc.renew && (!renewed || tc.recovered)
					if retry != want || resolve != want {
						t.Fatalf("renewed=%v retry=%v resolve=%v, want %v", renewed, retry, resolve, want)
					}
				}
				if !strings.Contains(buf.String(), tc.want) || strings.Contains(buf.String(), "secret") {
					t.Fatal(buf.String())
				}
				if tc.recovered && !strings.Contains(buf.String(), "previous_failures=1") {
					t.Fatal(buf.String())
				}
				if !isConsoleEnded(err) {
					b.status(Error, err)
					msg := b.State().LastError
					if !strings.HasPrefix(msg, tc.want) || strings.Contains(msg, "secret") || !strings.Contains(buf.String(), "failures=2") {
						t.Fatal(msg, buf.String())
					}
					if tc.refreshErr != nil && !strings.Contains(msg, "请重新登录") {
						t.Fatal(msg)
					}
				}
			})
		})
	}
}

func TestKeepaliveWithLiveAudio(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		code                   int
		advance, rejectRefresh bool
		want                   string
	}{
		{"explicit end", 200, true, false, "session_ended"},
		{"no further audio", 400, false, false, "HTTP 400"},
		{"permission denied", 403, true, false, "HTTP 403"},
		{"credentials rejected", 401, true, true, "HTTP 400"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				stats := &rtc.Counters{}
				var buf bytes.Buffer
				b := &Controller{counters: stats, opts: Options{Diagnostics: log.New(&buf, "", 0)}}
				client := xhome.Client{Base: "https://example.invalid", Bearer: func(_ context.Context, force bool) (string, error) {
					if force && tc.rejectRefresh {
						return "", &transport.StatusError{Code: 400}
					}
					return "test", nil
				}}
				const liveChecks = 6
				n := 0
				client.HTTP = &http.Client{Transport: fakeHTTP(func(r *http.Request) (*http.Response, error) {
					code, body := 200, `{"sessionId":"test"}`
					if strings.HasSuffix(r.URL.Path, "/keepalive") {
						n++
						if n > liveChecks+2 {
							t.Fatal("keepalive failed to stop")
						}
						code, body = 400, "private response"
						if n <= liveChecks || tc.advance {
							stats.Decoded.Add(1500)
						}
						if n > liveChecks {
							code = tc.code
							if code == 200 {
								body = `{"code":"SessionNotActive"}`
							}
						}
					}
					return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
				})}
				session, err := client.Start(t.Context(), "test")
				if err != nil {
					t.Fatal(err)
				}
				err = b.keepalive(t.Context(), session)
				wantChecks := liveChecks + 2
				if tc.code == 200 {
					wantChecks--
				}
				if result(err) != tc.want || n != wantChecks || errors.Is(err, xhome.ErrCredentials) != tc.rejectRefresh {
					t.Fatalf("requests=%d error=%v", n, err)
				}
				if strings.Count(buf.String(), "audio_progress=true") != liveChecks || strings.Contains(buf.String(), "private") {
					t.Fatal(buf.String())
				}
			})
		})
	}
}

func TestRetrySession(t *testing.T) {
	b := &Controller{opts: Options{Reconnect: true}}
	for _, err := range []error{rtc.ErrConsoleDisconnected, xhome.ErrSessionEnded, &transport.StatusError{Code: 403}} {
		if retry, _ := b.retrySession(err, false); retry {
			t.Fatalf("retry on %v", err)
		}
	}
	timeout := &keepaliveError{cause: fmt.Errorf("secret-id: %w", context.DeadlineExceeded)}
	if retry, resolve := b.retrySession(timeout, true); !retry || resolve || trayError(timeout) != "保活超时" {
		t.Fatal("timeout should use ordinary reconnect")
	}
	b.opts.Reconnect = false
	if retry, _ := b.retrySession(&keepaliveError{cause: &transport.StatusError{Code: 401}}, false); retry {
		t.Fatal("ignored --reconnect=false")
	}
}

func TestKeepaliveCanceled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		b := &Controller{}
		if err := b.keepalive(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}
