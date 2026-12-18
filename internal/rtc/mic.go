package rtc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/tphakala/go-opus/opus"

	"xboxpipe/internal/audio"
)

// RFC 7587 uses opus/48000/2 even for mono packets.
var opusCapability = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1;stereo=1"}

type chatSignaling interface {
	ChatSDP(context.Context, string, int) (string, error)
}
type source interface {
	Frames() <-chan audio.Frame
	Close() error
}

type microphone struct {
	mu         sync.Mutex
	closed     bool
	audio      *webrtc.RTPTransceiver
	open       func(context.Context, string) (source, error)
	chat       chatSignaling
	requestID  int
	track      *webrtc.TrackLocalStaticSample
	negotiated bool
	device     string
	cancel     context.CancelFunc
	done       chan struct{}
}

func (s *Counters) LastMicError() string {
	if msg := s.micError.Load(); msg != nil {
		return *msg
	}
	return ""
}

func (p *Peer) micState(active bool, err error) {
	var msg *string
	if err != nil {
		text := err.Error()
		msg = &text
		p.log("microphone: %v", err)
	}
	p.Stats.micError.Store(msg)
	p.Stats.MicActive.Store(active)
	select {
	case p.MicChanged <- struct{}{}:
	default:
	}
}

// The original sendrecv m-line already has a sender and an SSRC. AddTrack
// would create another audio section. Replace only its silent sample source,
// then signal chat to xHome once. Subsequent toggles retain the same RTP
// sequencer, ICE transport, DTLS keys and game audio receiver.
func (p *Peer) negotiateMic(ctx context.Context) error {
	m := &p.mic
	if m.chat == nil {
		return errors.New("chat SDP unavailable")
	}
	if m.track == nil {
		track, err := webrtc.NewTrackLocalStaticSample(opusCapability, "audio-mic", "xbox-mic")
		if err != nil {
			return err
		}
		sender := m.audio.Sender()
		if sender == nil {
			return errors.New("no negotiated audio sender")
		}
		if err = sender.ReplaceTrack(track); err != nil {
			return err
		}
		m.track = track
		go func() {
			var b [mtu]byte
			for {
				if _, _, err := sender.Read(b[:]); err != nil {
					return
				}
			}
		}()
	}
	// Pion otherwise reuses the Xbox answer's fmtp, which omits stereo=1.
	// Keep requesting stereo game audio even though we send a mono mic.
	if err := m.audio.SetCodecPreferences([]webrtc.RTPCodecParameters{{RTPCodecCapability: opusCapability}}); err != nil {
		return err
	}
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	m.requestID++
	// ICE is already established. Commit the local offer only once a valid
	// response arrives so timeout/cancellation leaves signaling stable.
	raw, err := m.chat.ChatSDP(ctx, offer.SDP, m.requestID)
	if err != nil {
		return err
	}
	answer := webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: raw}
	parsed, err := answer.Unmarshal()
	if err != nil {
		return err
	}
	duplex := false
	for _, md := range parsed.MediaDescriptions {
		mid, _ := md.Attribute("mid")
		if md.MediaName.Media != "audio" || mid != m.audio.Mid() || md.MediaName.Port.Value == 0 {
			continue
		}
		_, sendOnly := md.Attribute("sendonly")
		_, recvOnly := md.Attribute("recvonly")
		_, inactive := md.Attribute("inactive")
		duplex = !sendOnly && !recvOnly && !inactive
	}
	if !duplex {
		return errors.New("主机未接受双向语音")
	}
	if err = p.pc.SetLocalDescription(offer); err != nil {
		return err
	}
	if err = p.pc.SetRemoteDescription(answer); err != nil {
		return err
	}
	m.negotiated = true
	return nil
}

func micEncoder() (*opus.Encoder, error) {
	// go-opus v1.5 supports CELT / ApplicationAudio only. Use a bounded
	// mono voice bitrate and a moderate complexity for 20 ms frames.
	return opus.NewEncoder(opus.EncoderConfig{SampleRate: audio.Rate, Channels: 1, Bitrate: 32000, Complexity: 5, ConstrainedVBR: true})
}

func (m *microphone) stop() {
	if m.cancel != nil {
		m.cancel()
		<-m.done
		m.cancel = nil
	}
}

// ctx bounds enabling, including the HTTP exchange. An active microphone
// lives until disabled, device loss, or Close. Mic errors never enter Errors.
func (p *Peer) SetMicEnabled(ctx context.Context, enabled bool, device string) (err error) {
	m := &p.mic
	m.mu.Lock()
	defer m.mu.Unlock()
	if enabled && p.Stats.MicActive.Load() && m.device == device {
		return nil
	}
	m.stop()
	if !enabled {
		p.micState(false, nil)
		return nil
	}
	defer func() {
		if err != nil {
			p.micState(false, err)
		}
	}()
	if m.closed {
		return errors.New("peer closed")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if !m.negotiated {
		setup, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err = p.negotiateMic(setup); err != nil {
			return fmt.Errorf("语音协商失败: %w", err)
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	enc, err := micEncoder()
	if err != nil {
		return err
	}
	src, err := m.open(ctx, device)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		src.Close()
		return err
	}
	live, cancel := context.WithCancel(context.Background())
	// Release the microphone immediately even if the last network write stalls.
	closeSource := sync.OnceValue(src.Close)
	m.cancel = func() { cancel(); closeSource() }
	m.device, m.done = device, make(chan struct{})
	p.micState(true, nil)
	go func() {
		defer close(m.done)
		sendErr := p.sendMic(live, src.Frames(), enc, m.track)
		if closeErr := closeSource(); sendErr == nil {
			sendErr = closeErr
		}
		if live.Err() != nil {
			sendErr = nil
		}
		p.micState(false, sendErr)
	}()
	return nil
}

func (p *Peer) sendMic(ctx context.Context, frames <-chan audio.Frame, enc *opus.Encoder, track *webrtc.TrackLocalStaticSample) error {
	var buf [1500]byte
	for {
		select {
		case <-ctx.Done():
			return nil
		case pcm, ok := <-frames:
			if !ok || ctx.Err() != nil {
				return nil
			}
			n, err := enc.Encode(pcm[:], buf[:])
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
			if err = track.WriteSample(media.Sample{Data: buf[:n], Duration: 20 * time.Millisecond}); err != nil {
				return err
			}
			p.Stats.MicPacketsSent.Add(1)
		}
	}
}
