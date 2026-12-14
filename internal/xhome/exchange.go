package xhome

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/pion/webrtc/v4"
)

func (s *Session) exchange(ctx context.Context, kind string, body object, out any) error {
	path := s.path + "/" + kind
	if err := s.client.request(ctx, "POST", path, body, nil); err != nil {
		return err
	}
	for {
		var res struct {
			RequestID        json.Number
			ExchangeResponse string
			ErrorDetails     *struct {
				Code    json.RawMessage
				Message string
			}
		}
		if err := s.client.request(ctx, "GET", path, nil, &res); err != nil {
			return err
		}
		stale := kind == "sdp" && res.RequestID != "" && res.RequestID.String() != fmt.Sprint(body["requestId"])
		if e := res.ErrorDetails; !stale && e != nil && (e.Message != "" || len(e.Code) > 0 && string(e.Code) != "null" && string(e.Code) != "0") {
			return fmt.Errorf("%s exchange error %s: %s", kind, e.Code, e.Message)
		}
		if !stale && res.ExchangeResponse != "" {
			if err := json.Unmarshal([]byte(res.ExchangeResponse), out); err != nil {
				return fmt.Errorf("decode %s exchange: %w", kind, err)
			}
			answer, ok := out.(*sdpAnswer)
			if !ok {
				return nil
			}
			// Some responses only identify the request inside the JSON
			// string, others omit both IDs. Don't replay an old answer.
			want := fmt.Sprint(body["requestId"])
			if answer.RequestID != "" {
				stale = answer.RequestID.String() != want
			} else if res.RequestID == "" && s.lastSDP != "" {
				stale = answer.SDP == s.lastSDP
			}
			if !stale {
				if answer.SDP == "" {
					return errors.New("empty xHome SDP answer")
				}
				s.lastSDP = answer.SDP
				return nil
			}
			*answer = sdpAnswer{}
		}
		if err := s.wait(ctx); err != nil {
			return err
		}
	}
}

type sdpAnswer struct {
	RequestID json.Number
	SDP       string
}

func (s *Session) ChatSDP(ctx context.Context, offer string, requestID int) (string, error) {
	var answer sdpAnswer
	err := s.exchange(ctx, "sdp", object{
		"messageType": "offer", "requestId": requestID, "sdp": offer,
		"configuration": object{"isMediaStreamsChatRenegotiation": true},
	}, &answer)
	return answer.SDP, err
}

func (s *Session) SDP(ctx context.Context, offer string) (string, error) {
	version := func(lo, hi int) object { return object{"minVersion": lo, "maxVersion": hi} }
	var answer sdpAnswer
	err := s.exchange(ctx, "sdp", object{"messageType": "offer", "sdp": offer, "requestId": "1",
		"configuration": object{
			"chatConfiguration": object{"bytesPerSample": 2, "expectedClipDurationMs": 20, "format": object{"codec": "opus", "container": "webm"}, "numChannels": 1, "sampleFrequencyHz": 24000},
			"chat":              version(1, 1), "control": version(1, 3), "input": version(1, 9), "message": version(1, 1),
			"reliableinput": version(9, 9), "unreliableinput": version(9, 9),
		}}, &answer)
	return answer.SDP, err
}

func (s *Session) ICE(ctx context.Context, local []webrtc.ICECandidateInit) ([]webrtc.ICECandidateInit, error) {
	// The outbound array holds serialized JSON strings. The inbound exchange
	// wraps the entire array as a string and typically contains objects.
	candidates := make([]string, 0, len(local))
	for _, v := range local {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, string(b))
	}
	var raw []json.RawMessage
	if err := s.exchange(ctx, "ice", object{"candidates": candidates}, &raw); err != nil {
		return nil, err
	}
	var remote []webrtc.ICECandidateInit
	for _, b := range raw {
		if len(b) > 0 && b[0] == '"' {
			var encoded string
			if err := json.Unmarshal(b, &encoded); err != nil {
				return nil, err
			}
			b = []byte(encoded)
		}
		// Some Xbox clients represent the m-line index as a quoted number.
		var wire struct {
			Candidate                string
			SDPMid, UsernameFragment *string
			SDPMLineIndex            *json.Number
		}
		if err := json.Unmarshal(b, &wire); err != nil {
			return nil, err
		}
		v := webrtc.ICECandidateInit{Candidate: wire.Candidate, SDPMid: wire.SDPMid, UsernameFragment: wire.UsernameFragment}
		if wire.SDPMLineIndex != nil {
			index, err := strconv.ParseUint(wire.SDPMLineIndex.String(), 10, 16)
			if err != nil {
				return nil, fmt.Errorf("ICE m-line: %w", err)
			}
			line := uint16(index)
			v.SDPMLineIndex = &line
		}
		remote = append(remote, v)
	}
	return remote, nil
}
