package xal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"xboxpipe/internal/config"
	"xboxpipe/internal/transport"
)

const (
	msalClientID       = transferID
	msalScope          = "xboxlive.signin openid profile offline_access"
	msalDeviceCodeURL  = "https://login.microsoftonline.com/consumers/oauth2/v2.0/devicecode"
	msalTokenURL       = "https://login.microsoftonline.com/consumers/oauth2/v2.0/token"
	xboxUserAuthURL    = "https://user.auth.xboxlive.com/user/authenticate"
	xboxXSTSAuthURL    = "https://xsts.auth.xboxlive.com/xsts/authorize"
	xboxXHomeLoginURL  = "https://xhome.gssv-play-prod.xboxlive.com/v2/login/user"
	xboxOrigin         = "https://www.xbox.com"
	xboxReferer        = "https://www.xbox.com/"
	msalBrowserUA      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	msalAuthMode       = "msal"
	xalAuthMode        = "xal"
	defaultPollSeconds = 5
)

type DeviceCode struct {
	UserCode        string `json:"user_code"`
	DeviceCode      string `json:"device_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
	Message         string `json:"message"`
}

func (c Client) LoginDeviceCode(ctx context.Context, show func(DeviceCode)) error {
	dc, err := c.startDeviceCode(ctx)
	if err != nil {
		return err
	}
	if show != nil {
		show(dc)
	}
	tok, err := c.pollDeviceCode(ctx, dc)
	if err != nil {
		return err
	}
	if tok.Refresh == "" {
		return errors.New("Microsoft did not return a refresh token")
	}
	t := config.Tokens{AuthMode: msalAuthMode, Refresh: tok.Refresh}
	return c.exchangeMSALForXHome(ctx, &t, tok.Access)
}

func (c Client) startDeviceCode(ctx context.Context) (DeviceCode, error) {
	var dc DeviceCode
	form := url.Values{
		"client_id": {msalClientID},
		"scope":     {msalScope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, msalDeviceCodeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return dc, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := transport.Do(c.HTTP, req, &dc); err != nil {
		return dc, err
	}
	if dc.DeviceCode == "" || dc.UserCode == "" || dc.VerificationURI == "" {
		return dc, errors.New("incomplete device code response from Microsoft")
	}
	return dc, nil
}

func (c Client) pollDeviceCode(ctx context.Context, dc DeviceCode) (liveToken, error) {
	interval := time.Duration(dc.Interval) * time.Second
	if interval <= 0 {
		interval = defaultPollSeconds * time.Second
	}
	if c.PollInterval > 0 {
		interval = c.PollInterval
	}
	expires := time.Duration(dc.ExpiresIn) * time.Second
	if expires <= 0 {
		expires = 15 * time.Minute
	}
	deadline := time.Now().Add(expires)

	form := url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"client_id":   {msalClientID},
		"device_code": {dc.DeviceCode},
	}
	encoded := form.Encode()

	for {
		if time.Now().After(deadline) {
			return liveToken{}, errors.New("device code sign-in timed out, run login again")
		}
		select {
		case <-ctx.Done():
			return liveToken{}, ctx.Err()
		case <-time.After(interval):
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, msalTokenURL, strings.NewReader(encoded))
		if err != nil {
			return liveToken{}, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return liveToken{}, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if readErr != nil {
			return liveToken{}, readErr
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var tok liveToken
			if err := json.Unmarshal(body, &tok); err != nil {
				return liveToken{}, err
			}
			if tok.Access == "" {
				return liveToken{}, errors.New("Microsoft did not return an access token")
			}
			return tok, nil
		}

		var oauthErr struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &oauthErr)
		switch oauthErr.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += 5 * time.Second
			continue
		case "authorization_declined":
			return liveToken{}, errors.New("Microsoft sign-in was declined")
		case "expired_token":
			return liveToken{}, errors.New("device code expired, run login again")
		default:
			if oauthErr.Error != "" {
				return liveToken{}, fmt.Errorf("Microsoft sign-in failed (%s)", oauthErr.Error)
			}
			return liveToken{}, &transport.StatusError{Code: resp.StatusCode, Endpoint: "POST login.microsoftonline.com/consumers/oauth2/v2.0/token"}
		}
	}
}

func (c Client) refreshMSAL(ctx context.Context, t *config.Tokens) error {
	access, err := c.refreshAccess(ctx, t)
	if err != nil {
		return err
	}
	return c.exchangeMSALForXHome(ctx, t, access)
}

// Stream and console management use different Xbox tickets. Keep the shared
// Microsoft refresh token up to date before exchanging either ticket.
func (c Client) refreshAccess(ctx context.Context, t *config.Tokens) (string, error) {
	if t.Refresh == "" {
		return "", errors.New("invalid credentials, run login")
	}
	var tok liveToken
	var err error
	if t.AuthMode == msalAuthMode {
		tok, err = c.refreshMSALToken(ctx, t.Refresh)
	} else {
		tok, err = c.oauth(ctx, url.Values{"client_id": {appID}, "grant_type": {"refresh_token"}, "refresh_token": {t.Refresh}, "scope": {scope}})
	}
	if err != nil {
		return "", fmt.Errorf("refresh failed (run login if expired): %w", err)
	}
	if tok.Access == "" {
		return "", errors.New("Microsoft did not return an access token on refresh")
	}
	if tok.Refresh != "" && tok.Refresh != t.Refresh {
		t.Refresh = tok.Refresh
		if err := c.Store.Save(*t); err != nil {
			return "", err
		}
	}
	return tok.Access, nil
}

func (c Client) refreshMSALToken(ctx context.Context, refresh string) (liveToken, error) {
	form := url.Values{
		"client_id":     {msalClientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"scope":         {msalScope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, msalTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return liveToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cache-Control", "no-store, must-revalidate, no-cache")
	var tok liveToken
	_, err = transport.Do(c.HTTP, req, &tok)
	return tok, err
}

func (c Client) exchangeMSALForXHome(ctx context.Context, t *config.Tokens, accessToken string) error {
	return c.exchangeRPSForXHome(ctx, t, "d="+accessToken)
}

func (c Client) exchangeRPSForXHome(ctx context.Context, t *config.Tokens, rpsTicket string) error {
	xsts, err := c.exchangeXSTS(ctx, rpsTicket, "http://gssv.xboxlive.com/")
	if err != nil {
		return err
	}
	return c.finishXHomeLogin(ctx, t, xsts.Token)
}

type xstsTicket struct {
	Token         string
	DisplayClaims struct {
		XUI []struct{ UHS string }
	}
}

func (c Client) exchangeXSTS(ctx context.Context, rpsTicket, audience string) (xstsTicket, error) {
	var userAuth struct{ Token string }
	if err := c.postXboxWebJSON(ctx, xboxUserAuthURL, object{
		"Properties": object{
			"AuthMethod": "RPS",
			"RpsTicket":  rpsTicket,
			"SiteName":   "user.auth.xboxlive.com",
		},
		"RelyingParty": "http://auth.xboxlive.com",
		"TokenType":    "JWT",
	}, false, &userAuth); err != nil {
		return xstsTicket{}, err
	}
	if userAuth.Token == "" {
		return xstsTicket{}, errors.New("missing Xbox user token")
	}

	var xsts xstsTicket
	if err := c.postXboxWebJSON(ctx, xboxXSTSAuthURL, object{
		"Properties": object{
			"SandboxId":  "RETAIL",
			"UserTokens": []string{userAuth.Token},
		},
		"RelyingParty": audience,
		"TokenType":    "JWT",
	}, true, &xsts); err != nil {
		return xstsTicket{}, err
	}
	if xsts.Token == "" {
		return xstsTicket{}, errors.New("missing XSTS token")
	}
	return xsts, nil
}

func (c Client) postXboxWebJSON(ctx context.Context, endpoint string, payload any, withXSTSHeaders bool, out any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("x-xbl-contract-version", "1")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", xboxOrigin)
	req.Header.Set("Referer", xboxReferer)
	if withXSTSHeaders {
		req.Header.Set("Accept", "*/*")
		req.Header.Set("ms-cv", "0")
		req.Header.Set("User-Agent", msalBrowserUA)
	}
	_, err = transport.Do(c.HTTP, req, out)
	return err
}

func (c Client) finishXHomeLogin(ctx context.Context, t *config.Tokens, xstsToken string) error {
	var stream struct {
		GSToken           string
		DurationInSeconds int
		OfferingSettings  struct {
			Regions []struct {
				BaseURI   string
				IsDefault bool
			}
		}
	}
	_, err := c.post(ctx, xboxXHomeLoginURL, object{"token": xstsToken, "offeringId": "xhome"}, nil, &stream)
	if err != nil {
		return err
	}
	base := ""
	for _, r := range stream.OfferingSettings.Regions {
		if base == "" || r.IsDefault {
			base = r.BaseURI
		}
		if r.IsDefault {
			break
		}
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || stream.GSToken == "" || stream.DurationInSeconds <= 0 {
		return errors.New("missing xHome token, lifetime or HTTPS region")
	}
	t.GS, t.BaseURI = stream.GSToken, strings.TrimRight(base, "/")
	t.Expires = time.Now().Add(time.Duration(stream.DurationInSeconds) * time.Second)
	return c.Store.Save(*t)
}
