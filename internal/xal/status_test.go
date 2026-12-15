package xal

import (
	"errors"
	"net/http"
	"testing"
)

func TestReadConsoleStatus(t *testing.T) {
	const devices = "/lists/devices?queryCurrentDevice=false&includeStorageDevices=true"
	for _, tc := range []struct {
		name, list, detail string
		wantTotal          uint64
		wantPlayback       string
		wantErr            error
	}{
		{"selected console and default drive",
			`{"status":{"errorCode":"OK"},"result":[{"id":"other","powerState":"Off"},{"id":"console","powerState":"On","remoteManagementEnabled":true,"consoleStreamingEnabled":false,"storageDevices":[{"isDefault":false,"freeSpaceBytes":21,"totalSpaceBytes":34},{"isDefault":true,"freeSpaceBytes":0.0,"totalSpaceBytes":4000000000000.0}]}]}`,
			`{"status":{"errorCode":"OK"},"id":"CONSOLE","playbackState":"Playing"}`, 4000000000000, "Playing", nil},
		{"missing free space and mismatched media",
			`{"status":{"errorCode":"OK"},"result":[{"id":"console","powerState":"On","storageDevices":[{"isDefault":true,"totalSpaceBytes":234}]}]}`,
			`{"status":{"errorCode":"OK"},"id":"other","playbackState":"Playing"}`, 0, "", nil},
		{"invalid capacity and missing media",
			`{"status":{"errorCode":"OK"},"result":[{"id":"console","powerState":"On","storageDevices":[{"isDefault":true,"freeSpaceBytes":300,"totalSpaceBytes":234}]}]}`,
			"", 0, "", nil},
		{"unpaired", `{"status":{"errorCode":"XboxNotPaired"}}`, "", 0, "", ErrRemoteDisabled},
		{"wrong console", `{"status":{"errorCode":"OK"},"result":[{"id":"other"}]}`, "", 0, "", errConsoleMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ConsoleReader{auth: "test", http: &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
				if req.Method != "GET" || req.Header.Get("Authorization") != "test" || req.Header.Get("x-xbl-contract-version") != "4" {
					t.Fatal("status must use authenticated reads only")
				}
				switch req.URL.RequestURI() {
				case devices:
					return jsonResp(200, tc.list), nil
				case "/consoles/console":
					if tc.detail == "" {
						return jsonResp(503, ""), nil
					}
					return jsonResp(200, tc.detail), nil
				default:
					t.Fatal("unexpected endpoint")
					return nil, nil
				}
			})}}
			got, err := r.Read(t.Context(), "console")
			if !errors.Is(err, tc.wantErr) || got.Total != tc.wantTotal || got.Playback != tc.wantPlayback || err == nil && got.Power != "On" {
				t.Fatalf("incorrect status: %+v, %v", got, err)
			}
			if got.Total > 0 && (got.Free != 0 || got.Remote == nil || !*got.Remote || got.Streaming == nil || *got.Streaming) {
				t.Fatal("lost zero or false value")
			}
		})
	}
}
