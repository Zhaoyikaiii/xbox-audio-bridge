package xhome

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestChatSDP(t *testing.T) {
	var polls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/session/sdp" {
			t.Error(r.URL.Path)
		}
		if r.Method == "POST" {
			var v object
			if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
				t.Error(err)
			}
			cfg, _ := v["configuration"].(object)
			if v["requestId"] != float64(2) || v["messageType"] != "offer" || v["sdp"] != "new offer" || len(cfg) != 1 || cfg["isMediaStreamsChatRenegotiation"] != true {
				t.Error(v)
			}
			w.WriteHeader(202)
			return
		}
		polls++
		switch polls {
		case 1:
			w.WriteHeader(204)
		case 2:
			fmt.Fprint(w, `{"requestId":1,"exchangeResponse":"{}"}`)
		case 3:
			fmt.Fprint(w, `{"exchangeResponse":"{\"requestId\":\"1\",\"sdp\":\"wrong\"}"}`)
		case 4:
			fmt.Fprint(w, `{"exchangeResponse":"{\"sdp\":\"old\"}"}`)
		default:
			fmt.Fprint(w, `{"exchangeResponse":"{\"requestId\":2,\"sdp\":\"current\"}"}`)
		}
	}))
	defer srv.Close()
	s := Session{path: "/session", lastSDP: "old", client: &Client{HTTP: srv.Client(), Base: srv.URL, pollInterval: time.Millisecond, Bearer: func(context.Context, bool) (string, error) { return "test", nil }}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if got, err := s.ChatSDP(ctx, "new offer", 2); err != nil || got != "current" {
		t.Fatal(got, err)
	}
}
