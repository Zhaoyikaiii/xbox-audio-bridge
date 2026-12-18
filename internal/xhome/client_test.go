package xhome

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
)

func TestHomeSession(t *testing.T) {
	const prefix = "/v5/sessions/home/"
	const path = prefix + "abc"
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := r.Method + " " + r.URL.Path
		hits[key]++
		count := hits[key]
		if r.Header.Get("X-Gssv-Client") != "XboxComBrowser" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" || !json.Valid([]byte(r.Header.Get("X-MS-Device-Info"))) {
			t.Error("missing signaling headers", key)
		}
		if r.Header.Get("Authorization") == "Bearer expired" {
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("Authorization") != "Bearer good" {
			t.Error("wrong bearer")
		}
		var v object
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Error(err)
				return
			}
		}
		switch key {
		case "GET /v6/servers/home":
			fmt.Fprint(w, `{"results":[{"deviceName":"Living room","serverId":"123","powerState":"On","consoleType":"SeriesX"}]}`)
		case "POST " + prefix + "play":
			if v["serverId"] != "123" || v["titleId"] != "" || v["settings"].(object)["nanoVersion"] != "V3;WebrtcTransport.dll" {
				t.Error(v)
			}
			w.WriteHeader(202)
			fmt.Fprint(w, `{"sessionPath":"v5/sessions/home/abc","sessionId":"abc","state":"Provisioning"}`)
		case "GET " + path + "/state":
			if count <= 2 {
				fmt.Fprint(w, `{"state":"ReadyToConnect"}`)
				return
			}
			fmt.Fprint(w, `{"state":"Provisioned"}`)
		case "POST " + path + "/connect":
			if v["userToken"] != "transfer" {
				t.Error(v)
			}
			w.WriteHeader(204)
		case "POST " + path + "/sdp":
			cfg := v["configuration"].(object)
			if v["sdp"] != "local" || v["messageType"] != "offer" || v["requestId"] != "1" || cfg["control"].(object)["maxVersion"] != float64(3) || cfg["input"].(object)["maxVersion"] != float64(9) {
				t.Error(v)
			}
			w.WriteHeader(202)
		case "GET " + path + "/sdp":
			if count == 1 {
				w.WriteHeader(204)
				return
			}
			fmt.Fprint(w, `{"exchangeResponse":"{\"sdp\":\"remote\"}","errorDetails":{"code":null,"message":null}}`)
		case "POST " + path + "/ice":
			encoded := v["candidates"].([]any)[0].(string)
			var c webrtc.ICECandidateInit
			if json.Unmarshal([]byte(encoded), &c) != nil || c.Candidate != "candidate:local" || c.UsernameFragment == nil || *c.UsernameFragment != "ufrag" {
				t.Error(encoded)
			}
			w.WriteHeader(202)
		case "GET " + path + "/ice":
			if count == 1 {
				fmt.Fprint(w, `{"exchangeResponse":null}`)
				return
			}
			fmt.Fprint(w, `{"exchangeResponse":"[{\"candidate\":\"a=candidate:remote\",\"sdpMLineIndex\":\"0\"},{\"candidate\":\"a=end-of-candidates\",\"sdpMLineIndex\":1}]"}`)
		case "POST " + path + "/keepalive":
			if v == nil || len(v) != 0 {
				t.Error(v)
			}
			w.WriteHeader(204)
		case "DELETE " + path:
			w.WriteHeader(204)
		default:
			t.Error(key)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	token := "expired"
	c := Client{HTTP: server.Client(), Base: server.URL, pollInterval: time.Millisecond, Bearer: func(_ context.Context, refresh bool) (string, error) {
		if refresh {
			token = "good"
		}
		return token, nil
	}}
	consoles, err := c.Consoles(ctx)
	if err != nil || len(consoles) != 1 || consoles[0].ID != "123" || consoles[0].Name != "Living room" {
		t.Fatal(err, consoles)
	}
	s, err := c.Start(ctx, consoles[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Provision(ctx, func(context.Context) (string, error) { return "transfer", nil }, func(state string) error { t.Log(state); return nil })
	if err != nil {
		t.Fatal(err)
	}
	answer, err := s.SDP(ctx, "local")
	if err != nil || answer != "remote" {
		t.Fatal(answer, err)
	}
	ufrag := "ufrag"
	remote, err := s.ICE(ctx, []webrtc.ICECandidateInit{{Candidate: "candidate:local", UsernameFragment: &ufrag}})
	if err != nil || len(remote) != 2 || remote[0].Candidate != "a=candidate:remote" || remote[0].SDPMLineIndex == nil || *remote[0].SDPMLineIndex != 0 || remote[1].SDPMLineIndex == nil || *remote[1].SDPMLineIndex != 1 {
		t.Fatal(remote, err)
	}
	if err = s.Keepalive(ctx); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, key := range []string{"POST " + path + "/connect", "POST " + path + "/keepalive", "DELETE " + path} {
		if hits[key] != 1 {
			t.Error(key, hits)
		}
	}
	if hits["GET /v6/servers/home"] != 2 || hits["GET "+path+"/sdp"] != 2 || hits["GET "+path+"/ice"] != 2 {
		t.Fatal(hits)
	}
}

func TestCancelProvision(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := Session{client: &Client{}}
	if err := s.Provision(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
