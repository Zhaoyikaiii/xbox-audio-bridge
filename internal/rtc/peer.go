// Package rtc negotiates xHome audio, optional voice and lightweight video discard.
package rtc

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"

	"xboxpipe/internal/audio"
)

type Signaling interface {
	SDP(context.Context, string) (string, error)
	ICE(context.Context, []webrtc.ICECandidateInit) ([]webrtc.ICECandidateInit, error)
}

type Peer struct {
	pc         *webrtc.PeerConnection
	log        func(string, ...any)
	ring       *audio.Ring
	Errors     chan error
	Stats      Counters
	mic        microphone
	MicChanged chan struct{}
	Connected  chan struct{}
	InputLost  chan struct{}
	channels   channels
	menuVideo  atomic.Pointer[menuFeed]
}

type Counters struct {
	Audio, Lost, Late, Invalid, Decoded, Video, VideoBytes atomic.Uint64
	MicActive                                              atomic.Bool
	MicPacketsSent                                         atomic.Uint64
	GamepadPacketsSent                                     atomic.Uint64
	micError                                               atomic.Pointer[string]
}

func (p *Peer) fail(err error) {
	if err == nil {
		return
	}
	select {
	case p.Errors <- err:
	default:
	}
}

func (p *Peer) inputLost() {
	select {
	case p.InputLost <- struct{}{}:
	default:
	}
}

func newConnection() (*webrtc.PeerConnection, error) {
	var media webrtc.MediaEngine
	opus := webrtc.RTPCodecParameters{PayloadType: 111, RTPCodecCapability: opusCapability}
	if err := media.RegisterCodec(opus, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	// Prefer H.264 Main then constrained baseline and baseline as in Greenlight.
	for i, profile := range []string{"4d001f", "42e01f", "42001f"} {
		for mode := 1; mode >= 0; mode-- {
			h264 := webrtc.RTPCodecParameters{PayloadType: webrtc.PayloadType(96 + i*2 + 1 - mode), RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
				SDPFmtpLine: fmt.Sprintf("level-asymmetry-allowed=1;packetization-mode=%d;profile-level-id=%s", mode, profile)}}
			if err := media.RegisterCodec(h264, webrtc.RTPCodecTypeVideo); err != nil {
				return nil, err
			}
		}
	}
	var se webrtc.SettingEngine
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	se.SetReceiveMTU(mtu)
	// Keep RTCP reports. Skip video NACK/RTX, TWCC and per-packet stats.
	reg := &interceptor.Registry{}
	reg.Add(headerCache{})
	if err := webrtc.ConfigureRTCPReports(reg); err != nil {
		return nil, err
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(&media), webrtc.WithSettingEngine(se), webrtc.WithInterceptorRegistry(reg))
	return api.NewPeerConnection(webrtc.Configuration{})
}

func New(ring *audio.Ring, log func(string, ...any)) (*Peer, error) {
	pc, err := newConnection()
	if err != nil {
		return nil, err
	}
	p := &Peer{pc: pc, ring: ring, log: log, Errors: make(chan error, 1)}
	p.Connected = make(chan struct{}, 1)
	p.InputLost = make(chan struct{}, 1)
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		log("WebRTC: %s", s)
		if s == webrtc.PeerConnectionStateConnected {
			select {
			case p.Connected <- struct{}{}:
			default:
			}
		}
		if s == webrtc.PeerConnectionStateDisconnected {
			// A temporary ICE interruption must release local input even if
			// audio can recover without restarting the session.
			p.inputLost()
		}
		if s == webrtc.PeerConnectionStateFailed || s == webrtc.PeerConnectionStateClosed {
			p.fail(fmt.Errorf("WebRTC %s", s))
		}
	})
	pc.OnTrack(p.onTrack)
	// Keep Pion's silent placeholder until the first explicit mic request.
	p.MicChanged = make(chan struct{}, 1)
	p.mic.open = func(ctx context.Context, device string) (source, error) { return audio.OpenCapture(ctx, device) }
	if p.mic.audio, err = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio); err == nil {
		_, err = pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	}
	if err == nil {
		err = p.createChannels()
	}
	if err != nil {
		pc.Close()
		return nil, err
	}
	return p, nil
}

func (p *Peer) transport() *webrtc.ICETransport { return p.pc.SCTP().Transport().ICETransport() }

// NetworkRTT uses ICE's existing connectivity checks on the selected media
// path. Zero means there is no measurement for the current connection yet.
func (p *Peer) NetworkRTT() time.Duration {
	if p.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		return 0
	}
	return pairRTT(p.transport().GetSelectedCandidatePairStats())
}

func pairRTT(pair webrtc.ICECandidatePairStats, ok bool) time.Duration {
	if !ok || pair.ResponsesReceived == 0 || pair.CurrentRoundTripTime <= 0 {
		return 0
	}
	return time.Duration(pair.CurrentRoundTripTime * float64(time.Second))
}

func (p *Peer) Pair() string {
	pair, err := p.transport().GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return "pending"
	}
	a, b := pair.Local, pair.Remote
	return fmt.Sprintf("%s %s %s:%d -> %s %s:%d", a.Protocol, a.Typ, a.Address, a.Port, b.Typ, b.Address, b.Port)
}

func (p *Peer) Connect(ctx context.Context, sig Signaling) error {
	var local []webrtc.ICECandidateInit
	done := make(chan struct{})
	p.pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			close(done)
			return
		}
		local = append(local, c.ToJSON())
	})
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err = p.pc.SetLocalDescription(offer); err != nil {
		return err
	}
	answer, err := sig.SDP(ctx, offer.SDP)
	if err != nil {
		return err
	}
	if err = p.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		return fmt.Errorf("SDP answer: %w", err)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
	}
	// Pion flushes candidates again on subsequent SetLocalDescription.
	// The xHome ICE exchange and its completion channel are one-shot.
	p.pc.OnICECandidate(nil)
	if len(local) == 0 {
		return errors.New("no local UDP ICE candidates")
	}
	params, err := p.transport().GetLocalParameters()
	if err != nil {
		return err
	}
	for i := range local {
		local[i].UsernameFragment = &params.UsernameFragment
	}
	remote, err := sig.ICE(ctx, local)
	if err != nil {
		return err
	}
	expanded := expandICE(remote)
	p.log("ICE: %d local, %d remote UDP candidates", len(local), len(expanded))
	added := 0
	for _, c := range expanded {
		if err = p.pc.AddICECandidate(c); err != nil {
			p.log("ICE candidate rejected: %v", err)
			continue
		}
		added++
	}
	if added == 0 {
		return errors.New("no usable remote UDP ICE candidates")
	}
	p.mic.chat, _ = sig.(chatSignaling)
	p.mic.requestID = 1
	return nil
}

func (p *Peer) Close() error {
	p.SetGamepadAttached(false)
	p.mic.mu.Lock()
	p.mic.closed = true
	p.mic.stop()
	p.mic.mu.Unlock()
	return p.pc.Close()
}
