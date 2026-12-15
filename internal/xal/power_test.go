package xal

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"xboxpipe/internal/config"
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
			commands, polls := 0, 0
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
				case "POST " + managementURL + "/commands":
					commands++
					var req struct {
						Type, Command, LinkedXboxID, SessionID, Destination, SourceID string
						Parameters                                                    []object
					}
					if json.NewDecoder(r.Body).Decode(&req) != nil || req.Type != "Power" || req.Command != tc.command ||
						req.LinkedXboxID != "selected" || req.SessionID == "" || req.Destination != "Xbox" ||
						req.SourceID != "com.microsoft.smartglass" || len(req.Parameters) != 1 ||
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
			if store.tokens.Refresh != "new" || store.tokens.GS != "stream" || store.tokens.LastConsole != "other" {
				t.Fatal("lost stream credentials during token rotation")
			}
		})
	}
}
