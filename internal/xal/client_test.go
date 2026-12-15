package xal

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"xbox-audio-bridge/internal/config"
)

type memoryStore struct{ tokens config.Tokens }

func (s *memoryStore) Load() (config.Tokens, error) { return s.tokens, nil }
func (s *memoryStore) Save(tokens config.Tokens) error {
	s.tokens = tokens
	return nil
}

func TestXALSignature(t *testing.T) {
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000000, 999999999)
	body := []byte(`{"AppId":"000000004c20a908"}`)
	actual, err := signature(key, now, "/authenticate", "", body)
	if err != nil {
		t.Fatal(err)
	}
	same, _ := signature(key, now, "/authenticate", "", body)
	if actual != same {
		t.Fatal("not deterministic")
	}
	raw, err := base64.StdEncoding.DecodeString(actual)
	// 2023-11-14T22:13:20Z FILETIME, generated independently with DateTimeOffset.
	if err != nil || len(raw) != 76 || hex.EncodeToString(raw[:12]) != "0000000101da1747c66d0000" {
		t.Fatal("wrong XAL header layout")
	}
	// Independent byte-for-byte reconstruction of xal-node's sign() input.
	data := []byte("\x00\x00\x00\x01\x00\x01\xda\x17\x47\xc6\x6d\x00\x00\x00POST\x00/authenticate\x00\x00" + string(body) + "\x00")
	digest := sha256.Sum256(data)
	if !ecdsa.Verify(&key.PublicKey, digest[:], new(big.Int).SetBytes(raw[12:44]), new(big.Int).SetBytes(raw[44:])) {
		t.Fatal("wrong signed fields or IEEE-P1363 encoding")
	}
}

func TestRejectRedirect(t *testing.T) {
	for _, s := range []string{"https://auth?code=x&state=s", redirect + "?code=x&state=oops", redirect + "?error=denied", redirect + "?code=x"} {
		if _, err := parseRedirect(s, "s"); err == nil {
			t.Fatal(s)
		}
	}
	consoleLine := "Failed to launch '" + redirect + "/?code=abc123&state=s' because the scheme does not have a registered handler."
	got, err := parseRedirect(consoleLine, "s")
	if err != nil || got != "abc123" {
		t.Fatalf("extract console redirect: got=%q err=%v", got, err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func TestTransferForBoundXALRefresh(t *testing.T) {
	requests := 0
	c := Client{HTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.PostForm.Get("scope") != transferScope || r.PostForm.Get("refresh_token") != "bound" {
			t.Fatal("wrong grant")
		}
		if requests == 1 && r.PostForm.Get("client_id") == transferID {
			return &http.Response{StatusCode: 400, Body: http.NoBody}, nil
		}
		if requests != 2 || r.PostForm.Get("client_id") != appID || !r.PostForm.Has("code_verifier") {
			t.Fatal(r.PostForm)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"lpt":"console-grant"}`))}, nil
	})}}
	grant, err := c.Transfer(t.Context(), "bound")
	if err != nil || grant != "console-grant" {
		t.Fatal(grant, err)
	}
}

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLoginRefreshAndTransfer(t *testing.T) {
	var state, challenge, keyX string
	var refresh bool
	calls := 0
	mock := roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.Scheme != "https" {
			t.Fatal(r.URL)
		}
		h := make(http.Header)
		var v object
		if r.URL.Host != "login.live.com" {
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Fatal(err)
			}
			if r.URL.Path != "/v2/login/user" && (r.Header.Get("Signature") == "" || r.Header.Get("x-xbl-contract-version") != "1") {
				t.Fatal("missing signature")
			}
		}
		var reply string
		switch r.URL.String() {
		case "https://device.auth.xboxlive.com/device/authenticate":
			props := v["Properties"].(object)
			x := props["ProofKey"].(object)["x"].(string)
			if len(x) != 43 || (keyX != "" && x != keyX) || props["DeviceType"] != "Android" {
				t.Fatal("device proof changed")
			}
			keyX = x
			reply = `{"Token":"device"}`
		case "https://sisu.xboxlive.com/authenticate":
			q := v["Query"].(object)
			state = q["state"].(string)
			challenge = q["code_challenge"].(string)
			if len(state) != 86 || q["code_challenge_method"] != "S256" || v["TitleId"] != "328178078" {
				t.Fatal(q)
			}
			h.Set("X-SessionId", "session")
			reply = `{"MsaOauthRedirect":"https://example.test/login"}`
		case "https://login.live.com/oauth20_token.srf":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			f := r.PostForm
			if f.Get("client_id") == "1f907974-e22b-4810-a9de-d9647380c97e" {
				if f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != "rotated" || f.Get("scope") != "service::http://Passport.NET/purpose::PURPOSE_XBOX_CLOUD_CONSOLE_TRANSFER_TOKEN" {
					t.Fatal(f)
				}
				reply = `{"access_token":"transfer"}`
				break
			}
			if f.Get("client_id") != "000000004c20a908" || f.Get("scope") != "service::user.auth.xboxlive.com::MBI_SSL" {
				t.Fatal(f)
			}
			if refresh {
				if f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != "old" {
					t.Fatal(f)
				}
				reply = `{"access_token":"user","refresh_token":"rotated"}`
			} else {
				hash := sha256.Sum256([]byte(f.Get("code_verifier")))
				if f.Get("code") != "a+b" || f.Get("redirect_uri") != redirect || len(f.Get("code_verifier")) != 43 || b64(hash[:]) != challenge {
					t.Fatal("PKCE mismatch")
				}
				reply = `{"access_token":"user","refresh_token":"old"}`
			}
		case "https://sisu.xboxlive.com/authorize":
			if v["DeviceToken"] != "device" || v["AccessToken"] != "t=user" || v["ProofKey"].(object)["x"] != keyX || (!refresh && v["SessionId"] != "session") || (refresh && v["SessionId"] != nil) {
				t.Fatal(v)
			}
			reply = `{"DeviceToken":"bound","TitleToken":{"Token":"title"},"UserToken":{"Token":"userToken"}}`
		case "https://xsts.auth.xboxlive.com/xsts/authorize":
			if v["RelyingParty"] != "http://gssv.xboxlive.com/" || v["Properties"].(object)["DeviceToken"] != "bound" {
				t.Fatal(v)
			}
			reply = `{"Token":"xsts"}`
		case "https://xhome.gssv-play-prod.xboxlive.com/v2/login/user":
			if v["token"] != "xsts" || v["offeringId"] != "xhome" || r.Header.Get("X-Gssv-Client") != "XboxComBrowser" {
				t.Fatal(v)
			}
			reply = `{"gsToken":"gs","durationInSeconds":3600,"offeringSettings":{"regions":[{"baseUri":"https://other.test"},{"baseUri":"https://home.test/","isDefault":true}]}}`
		default:
			t.Fatal(r.URL)
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(reply))}, nil
	})
	c := Client{HTTP: &http.Client{Transport: mock}, Store: &memoryStore{}}
	err := c.Login(t.Context(), func(link string) (string, error) {
		if link != "https://example.test/login" {
			t.Fatal(link)
		}
		return redirect + "/?code=a%2Bb&state=" + state, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := c.Credentials(t.Context(), false)
	if err != nil || calls != 6 || tok.GS != "gs" || tok.BaseURI != "https://home.test" {
		t.Fatal("unexpected cached credentials", calls, err)
	}
	refresh = true
	tok.Expires = time.Now()
	if err = c.Store.Save(tok); err != nil {
		t.Fatal(err)
	}
	tok, err = c.Credentials(t.Context(), false)
	if err != nil || calls != 11 || tok.Refresh != "rotated" {
		t.Fatal("refresh", calls, err)
	}
	transfer, err := c.Transfer(t.Context(), tok.Refresh)
	if err != nil || transfer != "transfer" {
		t.Fatal("transfer", err)
	}
}
