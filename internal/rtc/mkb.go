package rtc

import (
	"encoding/binary"
	"math"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	reportMouse    uint16 = 32
	reportKeyboard uint16 = 64

	// W3C PointerEvent.buttons bitmask used by Greenlight MouseFrame.Buttons.
	MouseButtonLeft   uint8 = 1
	MouseButtonRight  uint8 = 2
	MouseButtonMiddle uint8 = 4
	MouseButtonX1     uint8 = 8
	MouseButtonX2     uint8 = 16
)

// MouseState matches Greenlight's native MouseFrame wire structure.
type MouseState struct {
	X, Y, WheelX, WheelY int32
	Buttons              uint8
	Relative             uint8 // 0 = Relative, 1 = Absolute
}

// KeyEvent matches Greenlight's native KeyboardFrame wire structure (VKey type = 2).
type KeyEvent struct {
	Pressed bool
	KeyCode uint8
}

func encodeMouse(b *[33]byte, sequence uint32, elapsed time.Duration, m MouseState) {
	le := binary.LittleEndian
	le.PutUint16(b[:], reportMouse)
	le.PutUint32(b[2:], sequence)
	le.PutUint64(b[6:], math.Float64bits(float64(elapsed)/float64(time.Millisecond)))
	b[14] = 1
	le.PutUint32(b[15:], uint32(m.X))
	le.PutUint32(b[19:], uint32(m.Y))
	le.PutUint32(b[23:], uint32(m.WheelX))
	le.PutUint32(b[27:], uint32(m.WheelY))
	b[31] = m.Buttons
	b[32] = m.Relative
}

func encodeKeyboard(b *[18]byte, sequence uint32, elapsed time.Duration, k KeyEvent) {
	le := binary.LittleEndian
	le.PutUint16(b[:], reportKeyboard)
	le.PutUint32(b[2:], sequence)
	le.PutUint64(b[6:], math.Float64bits(float64(elapsed)/float64(time.Millisecond)))
	b[14] = 1
	b[15] = 2 // 2 = Windows VKey (matches Greenlight packet.ts)
	if k.Pressed {
		b[16] = 1
	} else {
		b[16] = 0
	}
	b[17] = k.KeyCode
}

// SetNativeKBMAttached toggles local native Mouse & Keyboard forwarding.
// The remote attachment is announced at most once per session so switching back
// and forth between the laptop and Xbox stays purely local and never re-triggers
// Xbox remote-control notifications.
func (p *Peer) SetNativeKBMAttached(attached bool) error {
	c := &p.channels
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nativeAttached == attached {
		return nil
	}
	if !c.configured || attached && p.pc != nil && p.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		return errInputNotReady
	}
	if attached {
		if !c.remoteAttached {
			if err := c.send("control", []byte(addGamepad)); err != nil {
				return err
			}
			c.remoteAttached = true
		}
		c.nativeAttached = true
		return nil
	}
	c.nativeAttached = false
	return nil
}

func (p *Peer) SendMouse(m MouseState) error {
	c := &p.channels
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.nativeAttached {
		return errInputNotReady
	}
	return p.sendMouseLocked(m)
}

func (p *Peer) SendKeyboard(k KeyEvent) error {
	c := &p.channels
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.nativeAttached {
		return errInputNotReady
	}
	return p.sendKeyboardLocked(k)
}

func (p *Peer) sendMouseLocked(m MouseState) error {
	c := &p.channels
	c.sequence++
	encodeMouse(&c.mouseFrame, c.sequence, time.Since(c.start), m)
	if err := c.send("input", c.mouseFrame[:]); err != nil {
		return err
	}
	p.Stats.GamepadPacketsSent.Add(1)
	return nil
}

func (p *Peer) sendKeyboardLocked(k KeyEvent) error {
	c := &p.channels
	c.sequence++
	encodeKeyboard(&c.keyFrame, c.sequence, time.Since(c.start), k)
	if err := c.send("input", c.keyFrame[:]); err != nil {
		return err
	}
	p.Stats.GamepadPacketsSent.Add(1)
	return nil
}
