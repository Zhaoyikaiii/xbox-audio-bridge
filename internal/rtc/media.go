package rtc

import (
	"fmt"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/tphakala/go-opus/opus"

	"xboxpipe/internal/audio"
)

const mtu = 4096

// The only downstream RTP interceptor is Pion's synchronous report reader.
// Reuse its attribute map and header for each SSRC instead of allocating them
// per datagram. There is exactly one reader per track, which retains neither.
type headerCache struct{ interceptor.NoOp }

func (headerCache) NewInterceptor(string) (interceptor.Interceptor, error) {
	return &headerCache{}, nil
}

func (*headerCache) BindRemoteStream(_ *interceptor.StreamInfo, r interceptor.RTPReader) interceptor.RTPReader {
	attrs := make(interceptor.Attributes)
	var h *rtp.Header
	return interceptor.RTPReaderFunc(func(b []byte, _ interceptor.Attributes) (int, interceptor.Attributes, error) {
		n, _, err := r.Read(b, attrs)
		if err == nil {
			if h == nil {
				h, err = attrs.GetRTPHeader(b[:n])
			} else {
				_, err = h.Unmarshal(b[:n])
			}
		}
		return n, attrs, err
	})
}

func (p *Peer) onTrack(t *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
	p.log("track: %s", t.Codec().MimeType)
	go func() {
		var buf [mtu]byte
		for {
			if _, _, err := receiver.Read(buf[:]); err != nil {
				return
			}
		}
	}()
	if t.Kind() == webrtc.RTPCodecTypeVideo {
		go p.drain(t)
		return
	}
	go func() {
		if err := p.decode(t); err != nil {
			p.fail(fmt.Errorf("audio stream: %w", err))
		}
	}()
}

func (p *Peer) drain(t *webrtc.TrackRemote) {
	var buf [mtu]byte
	for {
		n, _, err := t.Read(buf[:])
		if err != nil {
			return
		}
		p.Stats.Video.Add(1)
		p.Stats.VideoBytes.Add(uint64(n))
		if feed := p.menuVideo.Load(); feed != nil {
			feed.push(buf[:n])
		}
	}
}

type stream struct {
	decoder *opus.Decoder
	ring    *audio.Ring
	stats   *Counters
	pcm     [audio.Rate * 120 / 1000 * audio.Channels]int16
	next    uint16
	started bool
}

func (p *Peer) decode(t *webrtc.TrackRemote) error {
	dec, err := opus.NewDecoder(audio.Rate, audio.Channels)
	if err != nil {
		return err
	}
	s := stream{decoder: dec, ring: p.ring, stats: &p.Stats}
	var buf [mtu]byte
	var pkt rtp.Packet
	for {
		n, _, err := t.Read(buf[:])
		if err != nil {
			return err
		}
		if pkt.Unmarshal(buf[:n]) != nil {
			p.Stats.Invalid.Add(1)
			continue
		}
		s.packet(pkt.SequenceNumber, pkt.Payload)
	}
}

func (s *stream) packet(seq uint16, payload []byte) {
	s.stats.Audio.Add(1)
	if s.started {
		// Signed subtraction handles wraparound. Do not rewind the stateful
		// decoder on late packets or synthesize an unbounded backlog after a gap.
		gap := int16(seq - s.next)
		if gap < 0 {
			s.stats.Late.Add(1)
			return
		}
		if gap > 0 {
			s.stats.Lost.Add(uint64(gap))
			samples := s.decoder.LastPacketDuration()
			if gap == 1 && samples > 0 && samples <= audio.Rate/50 {
				n, err := s.decoder.DecodeFEC(payload, s.pcm[:samples*2])
				if err == nil {
					s.ring.Push(s.pcm[:n*2])
				}
			} else {
				s.decoder.Reset()
			}
		}
	}
	s.started = true
	s.next = seq + 1
	if len(payload) == 0 {
		return
	}
	n, err := s.decoder.Decode(payload, s.pcm[:])
	if err != nil || n == 0 {
		s.stats.Invalid.Add(1)
		return
	}
	s.ring.Push(s.pcm[:n*2])
	s.stats.Decoded.Add(1)
}
