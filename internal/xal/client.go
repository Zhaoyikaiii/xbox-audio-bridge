// Package xal implements the XAL browser flow and xHome credential exchange.
package xal

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"xbox-audio-bridge/internal/config"
	"xbox-audio-bridge/internal/transport"
)

const (
	appID         = "000000004c20a908"
	Scheme        = "ms-xal-" + appID
	redirect      = Scheme + "://auth"
	scope         = "service::user.auth.xboxlive.com::MBI_SSL"
	live          = "https://login.live.com/oauth20_token.srf"
	sisu          = "https://sisu.xboxlive.com"
	transferID    = "1f907974-e22b-4810-a9de-d9647380c97e"
	transferScope = "service::http://Passport.NET/purpose::PURPOSE_XBOX_CLOUD_CONSOLE_TRANSFER_TOKEN"
)

type object = map[string]any

type tokenStore interface {
	Load() (config.Tokens, error)
	Save(config.Tokens) error
}

type Client struct {
	HTTP         *http.Client
	Store        tokenStore
	PollInterval time.Duration
}

func (c Client) post(ctx context.Context, endpoint string, payload any, k *ecdsa.PrivateKey, out any) (http.Header, error) {
	var data []byte
	var err error
	form, isForm := payload.(url.Values)
	if isForm {
		data = []byte(form.Encode())
	} else {
		data, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if !isForm || form.Get("client_id") != transferID {
		req.Header.Set("Cache-Control", "no-store, must-revalidate, no-cache")
	}
	switch {
	case k != nil:
		sig, err := signature(k, time.Now(), req.URL.EscapedPath(), "", data)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Signature", sig)
		req.Header.Set("x-xbl-contract-version", "1")
	case isForm:
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	default:
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-gssv-client", "XboxComBrowser")
	}
	return transport.Do(c.HTTP, req, out)
}

func (c Client) device(ctx context.Context, k *ecdsa.PrivateKey) (string, error) {
	nextID := func() string {
		return "{" + uuid.NewMD5(uuid.NameSpaceURL, []byte(strconv.FormatInt(time.Now().UnixMilli(), 10))).String() + "}"
	}
	var res struct{ Token string }
	_, err := c.post(ctx, "https://device.auth.xboxlive.com/device/authenticate", object{
		"Properties":   object{"AuthMethod": "ProofOfPossession", "Id": nextID(), "DeviceType": "Android", "SerialNumber": nextID(), "Version": "15.0", "ProofKey": proof(k)},
		"RelyingParty": "http://auth.xboxlive.com", "TokenType": "JWT",
	}, k, &res)
	if err == nil && res.Token == "" {
		err = errors.New("missing device token")
	}
	return res.Token, err
}

func extractRedirect(input string) string {
	s := strings.TrimSpace(input)
	if strings.HasPrefix(s, Scheme+"://") {
		return s
	}
	if i := strings.Index(s, Scheme+"://"); i >= 0 {
		rest := s[i:]
		if end := strings.IndexAny(rest, "'\" \t\r\n"); end >= 0 {
			return rest[:end]
		}
		return rest
	}
	return s
}

func parseRedirect(input, state string) (string, error) {
	u, err := url.Parse(extractRedirect(input))
	if err != nil || u.Scheme+"://"+u.Host != redirect || (u.Path != "" && u.Path != "/") || u.User != nil {
		return "", fmt.Errorf("expected full %s/?code=...&state=... URL", redirect)
	}
	q := u.Query()
	if q.Get("error") != "" {
		return "", errors.New("Microsoft sign-in was declined or failed")
	}
	if q.Get("state") != state || q.Get("code") == "" {
		return "", errors.New("login state mismatch or missing code, restart login")
	}
	return q.Get("code"), nil
}

type liveToken struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
}

func (c Client) oauth(ctx context.Context, f url.Values) (liveToken, error) {
	var res liveToken
	_, err := c.post(ctx, live, f, nil, &res)
	if err == nil && res.Access == "" {
		err = errors.New("Live did not return an access token")
	}
	return res, err
}

func (c Client) Login(ctx context.Context, prompt func(string) (string, error)) error {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	device, err := c.device(ctx, k)
	if err != nil {
		return err
	}
	verifier, state := randomString(32), randomString(64)
	challenge := sha256.Sum256([]byte(verifier))
	var res struct{ MsaOauthRedirect, SessionId string }
	h, err := c.post(ctx, sisu+"/authenticate", object{
		"AppId": appID, "TitleId": "328178078", "RedirectUri": redirect, "DeviceToken": device,
		"Sandbox": "RETAIL", "TokenType": "code", "Offers": []string{scope},
		"Query": object{"display": "android_phone", "code_challenge": b64(challenge[:]), "code_challenge_method": "S256", "state": state},
	}, k, &res)
	if err != nil {
		return err
	}
	if res.SessionId == "" {
		res.SessionId = h.Get("x-sessionid")
	}
	u, err := url.Parse(res.MsaOauthRedirect)
	if err != nil || u.Scheme != "https" || u.Host == "" || res.SessionId == "" {
		return errors.New("invalid SISU login session or redirect")
	}
	input, err := prompt(res.MsaOauthRedirect)
	if err != nil {
		return err
	}
	code, err := parseRedirect(input, state)
	if err != nil {
		return err
	}
	user, err := c.oauth(ctx, url.Values{"client_id": {appID}, "code": {code}, "code_verifier": {verifier}, "grant_type": {"authorization_code"}, "redirect_uri": {redirect}, "scope": {scope}})
	if err != nil {
		return err
	}
	if user.Refresh == "" {
		return errors.New("missing Live refresh token")
	}
	raw, err := k.Bytes()
	if err != nil {
		return err
	}
	t := config.Tokens{AuthMode: xalAuthMode, Key: raw, Refresh: user.Refresh}
	return c.authorize(ctx, k, &t, user.Access, device, res.SessionId)
}

func (c Client) authorize(ctx context.Context, k *ecdsa.PrivateKey, t *config.Tokens, access, device, session string) error {
	body := object{"AccessToken": "t=" + access, "AppId": appID, "DeviceToken": device, "Sandbox": "RETAIL", "SiteName": "user.auth.xboxlive.com", "UseModernGamertag": true, "ProofKey": proof(k)}
	if session != "" {
		body["SessionId"] = session
	}
	var auth struct {
		DeviceToken           string
		TitleToken, UserToken struct{ Token string }
	}
	if _, err := c.post(ctx, sisu+"/authorize", body, k, &auth); err != nil {
		return err
	}
	if auth.DeviceToken == "" || auth.UserToken.Token == "" || auth.TitleToken.Token == "" {
		// Modern accounts may omit TitleToken on SISU; fall back to standard RPS user auth.
		if rpsErr := c.exchangeRPSForXHome(ctx, t, "t="+access); rpsErr == nil {
			return nil
		}
		return fmt.Errorf("incomplete SISU authorization (device=%t user=%t title=%t); try default 'login' (MSAL device code)", auth.DeviceToken != "", auth.UserToken.Token != "", auth.TitleToken.Token != "")
	}
	var xsts struct{ Token string }
	_, err := c.post(ctx, xboxXSTSAuthURL, object{
		"Properties":   object{"SandboxId": "RETAIL", "DeviceToken": auth.DeviceToken, "TitleToken": auth.TitleToken.Token, "UserTokens": []string{auth.UserToken.Token}},
		"RelyingParty": "http://gssv.xboxlive.com/", "TokenType": "JWT",
	}, k, &xsts)
	if err != nil {
		return err
	}
	if xsts.Token == "" {
		return errors.New("missing XSTS token")
	}
	return c.finishXHomeLogin(ctx, t, xsts.Token)
}

// Credentials renews the signed-in user's tokens without browser interaction.
func (c Client) Credentials(ctx context.Context, force bool) (config.Tokens, error) {
	t, err := c.Store.Load()
	if err != nil {
		return t, fmt.Errorf("load credentials (run login): %w", err)
	}
	if !force && t.Valid(time.Now()) {
		return t, nil
	}
	if t.AuthMode == msalAuthMode {
		err = c.refreshMSAL(ctx, &t)
		return t, err
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), t.Key)
	if err != nil || t.Refresh == "" {
		return t, errors.New("invalid credentials, run login")
	}
	user, err := c.oauth(ctx, url.Values{"client_id": {appID}, "grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}, "scope": {scope}})
	if err != nil {
		return t, fmt.Errorf("refresh failed (run login if expired): %w", err)
	}
	if user.Refresh != "" && user.Refresh != t.Refresh {
		t.Refresh = user.Refresh
		if err = c.Store.Save(t); err != nil {
			return t, err
		}
	}
	device, err := c.device(ctx, k)
	if err != nil {
		return t, err
	}
	err = c.authorize(ctx, k, &t, user.Access, device, "")
	return t, err
}

// Transfer uses Greenlight's console transfer grant, distinct from XAL refresh.
func (c Client) Transfer(ctx context.Context, refresh string) (string, error) {
	user, err := c.oauth(ctx, url.Values{"client_id": {transferID}, "grant_type": {"refresh_token"}, "refresh_token": {refresh}, "scope": {transferScope}})
	if transport.IsStatus(err, 400) || transport.IsStatus(err, 401) {
		// An XAL refresh token can be bound to its original client. Only on
		// grant rejection, use xal-node's exchangeRefreshTokenForXcloudTransferToken.
		var legacy struct {
			LPT    string `json:"lpt"`
			Access string `json:"access_token"`
		}
		_, fallbackErr := c.post(ctx, live, url.Values{
			"client_id": {appID}, "scope": {transferScope}, "grant_type": {"refresh_token"},
			"refresh_token": {refresh}, "code": {""}, "code_verifier": {""}, "redirect_uri": {""},
		}, nil, &legacy)
		if fallbackErr != nil {
			return "", fmt.Errorf("console transfer: %v, XAL: %w", err, fallbackErr)
		}
		if legacy.LPT != "" {
			return legacy.LPT, nil
		}
		if legacy.Access != "" {
			return legacy.Access, nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("console transfer: %w", err)
	}
	return user.Access, nil
}
