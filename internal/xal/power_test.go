package xal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"xboxpipe/internal/config"
	"xboxpipe/internal/transport"
)

func TestConsolePower(t *testing.T) {
	for _, tc := range []struct {
		name, command, reply, operation string
		want                            error
	}{
		{"sleep", "TurnOff", "OK", "Succeeded", nil},
		{"wake", "WakeUp", "OK", "Succeeded", nil},
		{"disabled", "TurnOff", "RemoteManagementDisabled", "", ErrRemoteDisabled},
		{"denied", "TurnOff", "OK", "OffConsoleError", ErrPowerRejected},
		{"timeout", "WakeUp", "OK", "TimedOut", ErrPowerUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryStore{tokens: config.Tokens{AuthMode: msalAuthMode, Refresh: "old", GS: "stream", LastConsole: "other"}}
			commands, polls, reads := 0, 0, 0
			mock := roundTrip(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case msalTokenURL:
					return jsonResp(200, `{"access_token":"access","refresh_token":"new"}`), nil
				case xboxUserAuthURL:
					return jsonResp(200, `{"Token":"user"}`), nil
				case xboxXSTSAuthURL:
					var req struct{ RelyingParty string }
					if json.NewDecoder(r.Body).Decode(&req) != nil || req.RelyingParty != "http://xboxlive.com" {
						t.Fatal("incorrect ticket audience")
					}
					return jsonResp(200, `{"Token":"power","DisplayClaims":{"xui":[{"uhs":"hash"}]}}`), nil
				}
				if r.Header.Get("Authorization") != "XBL3.0 x=hash;power" || r.Header.Get("MS-CV") == "" {
					t.Fatal("missing console management authorization")
				}
				switch r.Method + " " + r.URL.String() {
				case "GET " + managementURL + "/lists/devices?queryCurrentDevice=false&includeStorageDevices=true":
					reads++
					return jsonResp(200, `{"status":{"errorCode":"OK"},"result":[{"id":"selected","powerState":"ConnectedStandby"}]}`), nil
				case "POST " + managementURL + "/commands":
					commands++
					var req struct {
						Type, Command, LinkedXboxID, SessionID, Destination, SourceID string
						Parameters                                                    []object
					}
					wantParams := 0
					if tc.command == "WakeUp" {
						wantParams = 1
					}
					if json.NewDecoder(r.Body).Decode(&req) != nil || req.Type != "Power" || req.Command != tc.command ||
						req.LinkedXboxID != "selected" || req.SessionID == "" || req.Destination != "Xbox" ||
						req.SourceID != "com.microsoft.smartglass" || req.Parameters == nil || len(req.Parameters) != wantParams ||
						r.Header.Get("skillplatform") != "RemoteManagement" || r.Header.Get("x-xbl-contract-version") != "4" {
						t.Fatal("incorrect power request")
					}
					return jsonResp(200, `{"status":{"errorCode":"`+tc.reply+`","errorMessage":"private"},"opId":"match"}`), nil
				case "GET " + managementURL + "/opStatus":
					polls++
					if r.Header.Get("x-xbl-deviceId") != "selected" || r.Header.Get("x-xbl-opId") != "match" || r.Header.Get("x-xbl-contract-version") != "3" {
						t.Fatal("incorrect status request")
					}
					return jsonResp(200, `{"status":{"errorCode":"OK"},"opStatusList":[{"opId":"other","operationStatus":"Error"},{"opId":"match","operationStatus":"`+tc.operation+`"}]}`), nil
				}
				t.Fatal("unexpected request")
				return nil, nil
			})
			c := Client{Store: store, HTTP: &http.Client{Transport: mock}}
			err := c.ConsolePower(t.Context(), "selected", tc.command == "WakeUp")
			if !errors.Is(err, tc.want) || err != nil && strings.Contains(err.Error(), "private") {
				t.Fatal(err)
			}
			if commands != 1 || tc.operation == "" && polls != 0 || tc.operation != "" && polls != 1 {
				t.Fatal(commands, polls)
			}
			if (reads == 1) != (tc.command == "TurnOff" && tc.want == nil) {
				t.Fatal("unexpected power state checks", reads)
			}
			if store.tokens.Refresh != "new" || store.tokens.GS != "stream" || store.tokens.LastConsole != "other" {
				t.Fatal("lost stream credentials during token rotation")
			}
		})
	}
}

func TestConfirmPowerOff(t *testing.T) {
	for _, tc := range []struct {
		state string
		want  error
		reads int
	}{
		{"Standby", nil, 2}, {"Off", nil, 2}, {"On", ErrStillOn, 5}, {"Unknown", ErrPowerUnknown, 5},
	} {
		t.Run(tc.state, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reads := 0
				r := ConsoleReader{http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
					if req.Method != "GET" || req.URL.Path != "/lists/devices" {
						t.Fatal("expected read-only status check")
					}
					reads++
					power := tc.state
					if reads == 1 {
						power = "On"
					}
					return jsonResp(200, `{"status":{"errorCode":"OK"},"result":[{"id":"other","powerState":"Off"},{"id":"selected","powerState":"`+power+`"}]}`), nil
				})}}
				if err := r.confirmPowerOff(t.Context(), "selected"); !errors.Is(err, tc.want) || reads != tc.reads {
					t.Fatal(err, reads)
				}
			})
		})
	}
}

func TestSleepServerErrors(t *testing.T) {
	for _, tc := range []struct {
		name             string
		send, poll, read int
		state, stage     string
		want             error
		polls, reads     int
	}{
		{"command failed, still on", 500, 0, 0, "On", "command", ErrStillOn, 0, 5},
		{"command ambiguous, standby", 500, 0, 0, "ConnectedStandby", "", nil, 0, 1},
		{"result transient", 200, 1, 0, "Standby", "", nil, 2, 1},
		{"result failed, standby", 200, 3, 0, "Standby", "", nil, 3, 1},
		{"result failed, still on", 200, 3, 0, "On", "operation", ErrStillOn, 3, 5},
		{"state transient", 200, 0, 1, "Off", "", nil, 1, 2},
		{"state unavailable", 200, 0, 5, "On", "state", ErrPowerUnknown, 1, 5},
		{"acknowledged but still on", 200, 0, 0, "On", "state", ErrStillOn, 1, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sends, polls, reads := 0, 0, 0
				reader := ConsoleReader{http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
					switch req.Method + " " + req.URL.Path {
					case "POST /commands":
						sends++
						return jsonResp(tc.send, `{"status":{"errorCode":"OK"},"opId":"match"}`), nil
					case "GET /opStatus":
						polls++
						if polls <= tc.poll {
							return jsonResp(500, "private"), nil
						}
						return jsonResp(200, `{"status":{"errorCode":"OK"},"opStatusList":[{"opId":"match","operationStatus":"Succeeded","succeeded":true}]}`), nil
					case "GET /lists/devices":
						reads++
						if reads <= tc.read {
							return jsonResp(500, "private"), nil
						}
						return jsonResp(200, `{"status":{"errorCode":"OK"},"result":[{"id":"other","powerState":"Off"},{"id":"selected","powerState":"`+tc.state+`"}]}`), nil
					default:
						t.Fatal("unexpected request")
						return nil, nil
					}
				})}}
				err := reader.Power(t.Context(), "selected", false)
				if !errors.Is(err, tc.want) || sends != 1 || polls != tc.polls || reads != tc.reads {
					t.Fatal(err, sends, polls, reads)
				}
				if tc.stage != "" {
					var stage *PowerError
					if !errors.As(err, &stage) || stage.Stage != tc.stage || strings.Contains(err.Error(), "private") {
						t.Fatal("incorrect failure details", err)
					}
					if (tc.send == 500 || tc.poll >= 3 || tc.read >= 5) && !transport.IsStatus(err, 500) {
						t.Fatal("lost original HTTP status")
					}
				}
			})
		})
	}
}

func TestDelayedStandby(t *testing.T) {
	for _, scenario := range []string{"delayed", "remains on", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				reads := 0
				reader := ConsoleReader{http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
					reads++
					if req.Method != "GET" || req.URL.Path != "/lists/devices" {
						t.Fatal("unexpected command during delayed confirmation")
					}
					state := "On"
					if scenario == "delayed" && time.Since(start) >= 85*time.Second {
						state = "ConnectedStandby"
					}
					if scenario == "canceled" {
						cancel()
					}
					return jsonResp(200, `{"status":{"errorCode":"OK"},"result":[{"id":"other","powerState":"Off"},{"id":"selected","powerState":"`+state+`"}]}`), nil
				})}}
				err := reader.WaitForStandby(ctx, "selected")
				switch scenario {
				case "delayed":
					if err != nil || time.Since(start) != 90*time.Second {
						t.Fatal(err, time.Since(start))
					}
				case "remains on":
					if !errors.Is(err, ErrStillOn) || reads != 12 || time.Since(start) > 120*time.Second {
						t.Fatal(err, reads)
					}
				case "canceled":
					if !errors.Is(err, context.Canceled) || reads != 1 {
						t.Fatal(err, reads)
					}
				}
			})
		})
	}
}
