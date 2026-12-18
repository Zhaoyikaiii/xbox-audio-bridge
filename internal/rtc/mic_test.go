package rtc

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/tphakala/go-opus/opus"

	"xboxpipe/internal/audio"
)

func tone() (f audio.Frame) {
	for i := range f {
		f[i] = int16(12000 * math.Sin(2*math.Pi*400*float64(i)/48000))
	}
	return f
}

func checkMicPacket(t *testing.T, b []byte) {
	t.Helper()
	dec, err := opus.NewDecoder(48000, 1)
	if err != nil {
		t.Fatal(err)
	}
	var f audio.Frame
	n, err := dec.Decode(b, f[:])
	if err != nil || n != 960 {
		t.Fatal(n, err)
	}
	peak := 0
	for _, v := range f {
		peak = max(peak, int(v))
	}
	if peak < 500 {
		t.Fatalf("decoded peak %d", peak)
	}
}

func TestMonoOpusLoopback(t *testing.T) {
	enc, err := micEncoder()
	if err != nil {
		t.Fatal(err)
	}
	var b [1500]byte
	f := tone()
	n, err := enc.Encode(f[:], b[:])
	if err != nil {
		t.Fatal(err)
	}
	checkMicPacket(t, b[:n])
}

type chatConsole struct {
	*localConsole
	calls int
}

func (c *chatConsole) SDP(ctx context.Context, offer string) (string, error) {
	answer, err := c.localConsole.SDP(ctx, offer)
	// The Xbox accepts stereo game audio but doesn't request a stereo mic.
	return strings.Replace(answer, ";stereo=1", "", 1), err
}

func (c *chatConsole) ChatSDP(_ context.Context, offer string, id int) (string, error) {
	c.calls++
	c.pc.OnICECandidate(nil)
	if !strings.Contains(offer, "a=fmtp:111 "+opusCapability.SDPFmtpLine) {
		return "", errors.New("lost stereo receive preference in chat offer")
	}
	if id != c.calls+1 || strings.Count(offer, "m=audio ") != 1 || !strings.Contains(offer, "xbox-mic audio-mic") {
		return "", fmt.Errorf("unexpected chat offer %d: %s", id, offer)
	}
	if c.calls == 1 {
		return "", errors.New("simulated HTTP failure")
	}
	if err := c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		return "", err
	}
	a, err := c.pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	return a.SDP, c.pc.SetLocalDescription(a)
}

type testMic struct {
	frames chan audio.Frame
	closed bool
}

func (m *testMic) Frames() <-chan audio.Frame { return m.frames }
func (m *testMic) Close() error               { m.closed = true; return nil }

func TestLocalPeerMic(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	pc, err := newConnection()
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	pc.OnDataChannel(func(*webrtc.DataChannel) {})
	a, err := webrtc.NewTrackLocalStaticRTP(opusCapability, "game", "console")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pc.AddTrack(a); err != nil {
		t.Fatal(err)
	}
	packets := make(chan *rtp.Packet, 32)
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		for {
			pkt, _, err := track.ReadRTP()
			if err != nil {
				return
			}
			select {
			case packets <- pkt:
			case <-ctx.Done():
				return
			}
		}
	})
	p, err := New(audio.NewRing(30, &audio.Levels{}), func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var src *testMic
	p.mic.open = func(_ context.Context, name string) (source, error) {
		if name == "denied" {
			return nil, errors.New("access denied")
		}
		src = &testMic{frames: make(chan audio.Frame, 4)}
		return src, nil
	}
	c := &chatConsole{localConsole: &localConsole{pc: pc, done: make(chan struct{})}}
	if err = p.Connect(ctx, c); err != nil {
		t.Fatal(err)
	}
	for p.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	game := func(i int) {
		t.Helper()
		if err := a.WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: uint16(i), Timestamp: uint32(960 * i)}, Payload: []byte{0xf8, 0xff, 0xfe}}); err != nil {
			t.Fatal(err)
		}
		for p.Stats.Decoded.Load() < uint64(i) {
			select {
			case <-ctx.Done():
				t.Fatal("game audio stalled")
			case err := <-p.Errors:
				t.Fatal(err)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	game(1)
	if err = p.SetMicEnabled(ctx, true, ""); err == nil || !strings.Contains(err.Error(), "simulated") || src != nil || p.pc.SignalingState() != webrtc.SignalingStateStable {
		t.Fatal(err)
	}
	if err = p.SetMicEnabled(ctx, true, "denied"); err == nil || p.Stats.LastMicError() != "access denied" || p.Stats.MicActive.Load() {
		t.Fatal(err)
	}
	game(2)
	for i := 0; i < 2; i++ {
		if err = p.SetMicEnabled(ctx, true, ""); err != nil {
			t.Fatal(err)
		}
		if !p.Stats.MicActive.Load() || p.Stats.LastMicError() != "" {
			t.Fatal("not live")
		}
		var ts uint32
		for j := 0; j < 3; j++ {
			src.frames <- tone()
			select {
			case pkt := <-packets:
				if j == 0 {
					checkMicPacket(t, pkt.Payload)
				} else if pkt.Timestamp-ts != 960 {
					t.Fatal("wrong sample duration")
				}
				ts = pkt.Timestamp
			case err := <-p.Errors:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal("missing microphone RTP")
			}
		}
		game(3 + i*2)
		if err = p.SetMicEnabled(ctx, false, ""); err != nil || !src.closed || p.Stats.MicActive.Load() {
			t.Fatal("did not close", err)
		}
		src.frames <- tone()
		select {
		case <-packets:
			t.Fatal("unexpected RTP while off")
		case <-time.After(100 * time.Millisecond):
		}
		game(4 + i*2)
	}
	if c.calls != 2 || p.Stats.MicPacketsSent.Load() != 6 {
		t.Fatal("unexpected renegotiation or RTP count")
	}
	t.Logf("uplink %d Opus packets, downlink %d, two clean stops", p.Stats.MicPacketsSent.Load(), p.Stats.Decoded.Load())
}
