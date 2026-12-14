package xal

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xbox-audio-bridge/internal/config"
)

func TestMSALDeviceCodeLoginAndRefresh(t *testing.T) {
	pollCount := 0
	var gotCode DeviceCode
	mock := roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case msalDeviceCodeURL:
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.PostForm.Get("client_id") != msalClientID || r.PostForm.Get("scope") != msalScope {
				t.Fatalf("unexpected devicecode form: %v", r.PostForm)
			}
			return jsonResp(200, `{"user_code":"ABCD1234","device_code":"dev-code","verification_uri":"https://www.microsoft.com/link","expires_in":900,"interval":1}`), nil
		case msalTokenURL:
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.PostForm.Get("grant_type") == "urn:ietf:params:oauth:grant-type:device_code" {
				pollCount++
				if pollCount == 1 {
					return jsonResp(400, `{"error":"authorization_pending"}`), nil
				}
				return jsonResp(200, `{"access_token":"msal-access-1","refresh_token":"msal-refresh-1"}`), nil
			}
			if r.PostForm.Get("grant_type") == "refresh_token" && r.PostForm.Get("refresh_token") == "msal-refresh-1" {
				return jsonResp(200, `{"access_token":"msal-access-2","refresh_token":"msal-refresh-2"}`), nil
			}
			t.Fatalf("unexpected token grant: %v", r.PostForm)
		case xboxUserAuthURL:
			var v object
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Fatal(err)
			}
			props := v["Properties"].(object)
			if props["RpsTicket"] != "d=msal-access-1" && props["RpsTicket"] != "d=msal-access-2" {
				t.Fatalf("unexpected RpsTicket: %v", props["RpsTicket"])
			}
			return jsonResp(200, `{"Token":"xbl-user-token"}`), nil
		case xboxXSTSAuthURL:
			var v object
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Fatal(err)
			}
			if v["RelyingParty"] != "http://gssv.xboxlive.com/" {
				t.Fatalf("unexpected relying party: %v", v["RelyingParty"])
			}
			return jsonResp(200, `{"Token":"xsts-gssv-token"}`), nil
		case xboxXHomeLoginURL:
			return jsonResp(200, `{"gsToken":"gs-msal-token","durationInSeconds":3600,"offeringSettings":{"regions":[{"baseUri":"https://uks.core.gssv-play-prodxhome.xboxlive.com","isDefault":true}]}}`), nil
		default:
			t.Fatalf("unexpected URL: %s", r.URL.String())
		}
		return nil, nil
	})

	store := config.Store{Path: filepath.Join(t.TempDir(), "tokens.json")}
	c := Client{HTTP: &http.Client{Transport: mock}, Store: store, PollInterval: time.Millisecond}
	if err := c.LoginDeviceCode(t.Context(), func(dc DeviceCode) { gotCode = dc }); err != nil {
		t.Fatalf("LoginDeviceCode: %v", err)
	}
	if gotCode.UserCode != "ABCD1234" || pollCount != 2 {
		t.Fatalf("gotCode=%+v pollCount=%d", gotCode, pollCount)
	}
	tok, err := c.Credentials(t.Context(), false)
	if err != nil || tok.AuthMode != msalAuthMode || tok.GS != "gs-msal-token" || tok.Refresh != "msal-refresh-1" {
		t.Fatalf("unexpected tokens: %+v err=%v", tok, err)
	}
	fresh, err := c.Credentials(t.Context(), true)
	if err != nil || fresh.Refresh != "msal-refresh-2" || fresh.GS != "gs-msal-token" {
		t.Fatalf("unexpected refreshed tokens: %+v err=%v", fresh, err)
	}
}

func TestSISUMissingTitleFallsBackToRPS(t *testing.T) {
	rpsCalled := false
	mock := roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case sisu + "/authorize":
			return jsonResp(200, `{"DeviceToken":"dev","UserToken":{"Token":"u"}}`), nil
		case xboxUserAuthURL:
			rpsCalled = true
			return jsonResp(200, `{"Token":"rps-user"}`), nil
		case xboxXSTSAuthURL:
			return jsonResp(200, `{"Token":"rps-xsts"}`), nil
		case xboxXHomeLoginURL:
			return jsonResp(200, `{"gsToken":"gs-fallback","durationInSeconds":3600,"offeringSettings":{"regions":[{"baseUri":"https://uks.core.gssv-play-prodxhome.xboxlive.com","isDefault":true}]}}`), nil
		default:
			t.Fatalf("unexpected URL: %s", r.URL.String())
		}
		return nil, nil
	})
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), bytes.Repeat([]byte{0x22}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store := config.Store{Path: filepath.Join(t.TempDir(), "tokens.json")}
	c := Client{HTTP: &http.Client{Transport: mock}, Store: store}
	tok := config.Tokens{AuthMode: xalAuthMode, Refresh: "r"}
	err = c.authorize(t.Context(), key, &tok, "live-access", "dev", "sess")
	if err != nil || !rpsCalled || tok.GS != "gs-fallback" {
		t.Fatalf("fallback failed: rpsCalled=%v tok=%+v err=%v", rpsCalled, tok, err)
	}
}

func jsonResp(code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
