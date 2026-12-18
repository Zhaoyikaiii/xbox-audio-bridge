//go:build windows && (amd64 || arm64)

package rtc

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
)

// Only one bounded, opt-in observer can see video. The normal reader
// discards packets without retaining a frame.
func (p *Peer) readMenuVideo(ctx context.Context, inspect func(menuImage, time.Time)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dec, err := openMenuDecoder()
	if err != nil {
		return err
	}
	defer dec.close()
	feed := &menuFeed{packets: make(chan menuPacket, 512)}
	if !p.menuVideo.CompareAndSwap(nil, feed) {
		return fmt.Errorf("video observer busy")
	}
	defer p.menuVideo.Store(nil)
	var dep codecs.H264Packet
	var pkt rtp.Packet
	var frame []byte
	var next uint16
	var started, ready bool
	var requested time.Time
	var ssrc uint32
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case b := <-feed.packets:
			if pkt.Unmarshal(b.data) != nil {
				continue
			}
			if !started || pkt.SequenceNumber != next || pkt.SSRC != ssrc || time.Since(b.received) > 200*time.Millisecond {
				frame = frame[:0]
				dep = codecs.H264Packet{}
				ready = false
			}
			started = true
			next = pkt.SequenceNumber + 1
			ssrc = pkt.SSRC
			if !ready && time.Since(requested) > time.Second {
				requested = time.Now()
				_ = p.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: ssrc}})
			}
			if !ready {
				data := pkt.Payload
				if len(data) == 0 {
					continue
				}
				typ := data[0] & 31
				if typ != 7 && !(typ == 24 && len(data) >= 4 && data[3]&31 == 7) {
					continue
				}
				ready = true
			}
			part, e := dep.Unmarshal(pkt.Payload)
			if e != nil || len(frame)+len(part) > 4<<20 {
				started = false
				continue
			}
			frame = append(frame, part...)
			if !pkt.Marker || len(frame) == 0 {
				continue
			}
			err = dec.decode(frame, func(m menuImage) { inspect(m, b.received) })
			frame = frame[:0]
			if err != nil {
				return err
			}
		}
	}
}
