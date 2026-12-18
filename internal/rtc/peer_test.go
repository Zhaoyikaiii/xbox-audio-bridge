package rtc

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"xboxpipe/internal/audio"
)

// A local SCTP + SRTP peer exercises the real wire path without an Xbox account.
type localConsole struct {
	pc         *webrtc.PeerConnection
	candidates []webrtc.ICECandidateInit
	done       chan struct{}
}

func (s *localConsole) SDP(_ context.Context, offer string) (string, error) {
	for _, field := range []string{"m=audio ", "opus/48000/2", "stereo=1", "m=video ", "H264/90000", "a=recvonly", "m=application "} {
		if !strings.Contains(offer, field) {
			return "", fmt.Errorf("missing %s", field)
		}
	}
	s.pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			close(s.done)
			return
		}
		s.candidates = append(s.candidates, c.ToJSON())
	})
	if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", err
	}
	a, err := s.pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	return a.SDP, s.pc.SetLocalDescription(a)
}

func (s *localConsole) ICE(ctx context.Context, candidates []webrtc.ICECandidateInit) ([]webrtc.ICECandidateInit, error) {
	for _, c := range candidates {
		if c.UsernameFragment == nil || *c.UsernameFragment == "" {
			return nil, fmt.Errorf("missing usernameFragment")
		}
		if err := s.pc.AddICECandidate(c); err != nil {
			return nil, err
		}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.done:
		return s.candidates, nil
	}
}

func TestLocalPeer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	pc, err := newConnection()
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	add := func(id string, codec webrtc.RTPCodecCapability) *webrtc.TrackLocalStaticRTP {
		track, err := webrtc.NewTrackLocalStaticRTP(codec, id, "console")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pc.AddTrack(track); err != nil {
			t.Fatal(err)
		}
		return track
	}
	a := add("audio", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2})
	v := add("video", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=4d001f"})
	events := make(chan string, 32)
	pc.OnDataChannel(func(d *webrtc.DataChannel) {
		events <- d.Label() + ":" + d.Protocol()
		d.OnMessage(func(m webrtc.DataChannelMessage) {
			if m.IsString {
				events <- "unexpected text"
				return
			}
			if string(m.Data) == handshake {
				if err := d.Send([]byte(`{"type":"HandshakeAck"}`)); err != nil {
					events <- err.Error()
				}
			}
			events <- d.Label()
		})
	})
	ring := audio.NewRing(30, &audio.Levels{})
	p, err := New(ring, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.NetworkRTT() != 0 {
		t.Fatal("unexpected latency before ICE connected")
	}
	if err = p.Connect(ctx, &localConsole{pc: pc, done: make(chan struct{})}); err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"chat:chatV1": 1, "control:controlV1": 1, "input:1.0": 1, "message:messageV1": 1, "message": 7, "input": 1, "control": 3}
	for len(want) > 0 {
		select {
		case k := <-events:
			if want[k] == 0 {
				t.Fatalf("unexpected wire message %q", k)
			}
			want[k]--
			if want[k] == 0 {
				delete(want, k)
			}
		case err := <-p.Errors:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatalf("waiting for %v", want)
		}
	}
	b, _ := base64.StdEncoding.DecodeString(frames[2].payload)
	for i := 1; i <= 4; i++ {
		h := rtp.Header{Version: 2, SequenceNumber: uint16(i), Timestamp: uint32(i * 960)}
		if err = a.WriteRTP(&rtp.Packet{Header: h, Payload: b}); err != nil {
			t.Fatal(err)
		}
		if err = v.WriteRTP(&rtp.Packet{Header: h, Payload: []byte{1, 2, 3}}); err != nil {
			t.Fatal(err)
		}
	}
	for p.Stats.Decoded.Load() < 4 || p.Stats.Video.Load() < 4 {
		select {
		case err := <-p.Errors:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatalf("RTP audio=%d video=%d", p.Stats.Decoded.Load(), p.Stats.Video.Load())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if ring.Stats().BufferedMS != 30 || p.Pair() == "pending" {
		t.Fatal("expected a full bounded queue and an ICE pair")
	}
	// A local ICE response can complete within a single clock tick. Require
	// a real response and compare the reading to a stable stats snapshot.
	for {
		pair, ok := p.transport().GetSelectedCandidatePairStats()
		if ok && pair.ResponsesReceived > 0 {
			got := p.NetworkRTT()
			after, valid := p.transport().GetSelectedCandidatePairStats()
			if valid && after.ResponsesReceived == pair.ResponsesReceived {
				if got != time.Duration(pair.CurrentRoundTripTime*float64(time.Second)) {
					t.Fatalf("got %v, ICE reported %g seconds", got, pair.CurrentRoundTripTime)
				}
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("no response for the selected ICE pair")
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Logf("Decoded %d Opus packets, discarded %d video packets", p.Stats.Decoded.Load(), p.Stats.Video.Load())
}

func TestPairRTT(t *testing.T) {
	pair := webrtc.ICECandidatePairStats{CurrentRoundTripTime: 0.00125, ResponsesReceived: 1}
	if pairRTT(pair, true) != 1250*time.Microsecond || pairRTT(pair, false) != 0 {
		t.Fatal("incorrect RTT conversion or missing pair handling")
	}
	pair.ResponsesReceived = 0
	if pairRTT(pair, true) != 0 {
		t.Fatal("unexpected reading before a response")
	}
}
