// Package xhome implements the home-console subset of the streaming service.
package xhome

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"xboxpipe/internal/transport"
)

// ErrSessionEnded indicates the Xbox console or xHome service closed the session.
var ErrSessionEnded = errors.New("xHome session ended")

// ErrCredentials distinguishes a rejected token refresh from an HTTP error
// returned by the session endpoint itself.
var ErrCredentials = errors.New("xHome credentials")

type Client struct {
	HTTP         *http.Client
	Base         string
	Bearer       func(ctx context.Context, forceRefresh bool) (string, error)
	pollInterval time.Duration
}

type Console struct {
	Name  string `json:"deviceName"`
	ID    string `json:"serverId"`
	Power string `json:"powerState"`
	Model string `json:"consoleType"`
}

type Session struct {
	client  *Client
	path    string
	initial string
	lastSDP string // SDP exchanges for a single peer are serialized.
}

type object = map[string]any

// Greenlight selects the Android device profile for its 720p setting.
const deviceInfo = `{"appInfo":{"env":{"clientAppId":"www.xbox.com","clientAppType":"browser","clientAppVersion":"21.1.98","clientSdkVersion":"8.5.3","httpEnvironment":"prod","sdkInstallId":""}},"dev":{"hw":{"make":"Microsoft","model":"unknown","sdktype":"web"},"os":{"name":"android","ver":"22631.2715","platform":"desktop"},"displayInfo":{"dimensions":{"widthInPixels":1920,"heightInPixels":1080},"pixelDensity":{"dpiX":2,"dpiY":2}},"browser":{"browserName":"chrome","browserVersion":"119.0"}}}`

func (c *Client) request(ctx context.Context, method, path string, payload, out any) error {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	for retry := false; ; retry = true {
		token, err := c.Bearer(ctx, retry)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrCredentials, err)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.Base+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Gssv-Client", "XboxComBrowser")
		req.Header.Set("X-MS-Device-Info", deviceInfo)
		req.Header.Set("Authorization", "Bearer "+token)
		_, err = transport.Do(c.HTTP, req, out)
		if retry || !transport.IsStatus(err, 401) {
			return err
		}
	}
}

func (c *Client) Consoles(ctx context.Context) ([]Console, error) {
	var list struct{ Results []Console }
	err := c.request(ctx, "GET", "/v6/servers/home", nil, &list)
	return list.Results, err
}

const sessions = "/v5/sessions/home/"

func (c *Client) Start(ctx context.Context, id string) (*Session, error) {
	var res struct{ SessionID, SessionPath, State string }
	err := c.request(ctx, "POST", sessions+"play", object{
		"clientSessionId": "", "titleId": "", "systemUpdateGroup": "", "serverId": id, "fallbackRegionNames": []string{},
		"settings": object{"nanoVersion": "V3;WebrtcTransport.dll", "enableOptionalDataCollection": false,
			"enableTextToSpeech": false, "highContrast": 0, "locale": "en-US", "useIceConnection": false,
			"timezoneOffsetMinutes": 120, "sdkType": "web", "osName": "windows"},
	}, &res)
	if err != nil {
		return nil, err
	}
	path := "/" + strings.Trim(res.SessionPath, "/")
	if path == "/" {
		path = sessions + res.SessionID
	}
	sid, ok := strings.CutPrefix(path, sessions)
	if !ok || sid == "" || sid == "." || sid == ".." || strings.ContainsAny(sid, "/?#%\\") {
		return nil, errors.New("invalid xHome session path")
	}
	return &Session{client: c, path: path, initial: res.State}, nil
}

func (s *Session) wait(ctx context.Context) error {
	d := s.client.pollInterval
	if d == 0 {
		d = 500 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (s *Session) Provision(ctx context.Context, transfer func(context.Context) (string, error), status func(string)) error {
	state := s.initial
	var previous string
	for {
		if state != "" && state != previous {
			status(state)
			switch state {
			case "Provisioned":
				return nil
			case "Failed", "Error":
				return fmt.Errorf("xHome session %s", state)
			case "ReadyToConnect":
				token, err := transfer(ctx)
				if err != nil {
					return err
				}
				if err = s.client.request(ctx, "POST", s.path+"/connect", object{"userToken": token}, nil); err != nil {
					return err
				}
			}
			previous = state
		}
		if err := s.wait(ctx); err != nil {
			return err
		}
		var res struct {
			State string
			Error json.RawMessage
		}
		if err := s.client.request(ctx, "GET", s.path+"/state", nil, &res); err != nil {
			return err
		}
		if len(res.Error) > 0 && string(res.Error) != "null" && string(res.Error) != "false" {
			return errors.New("xHome reported a session error")
		}
		state = res.State
	}
}

func (s *Session) Keepalive(ctx context.Context) error {
	var res struct{ Code string }
	if err := s.client.request(ctx, "POST", s.path+"/keepalive", object{}, &res); err != nil {
		return err
	}
	if res.Code == "SessionNotActive" || res.Code == "SessionNotFound" {
		return fmt.Errorf("%w (%s)", ErrSessionEnded, res.Code)
	}
	return nil
}

func (s *Session) Delete(ctx context.Context) error {
	err := s.client.request(ctx, "DELETE", s.path, nil, nil)
	if transport.IsStatus(err, 404) {
		return nil
	}
	return err
}
