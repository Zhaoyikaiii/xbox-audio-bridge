package rtc

import (
	"encoding/binary"
	"errors"
	"math"
	"time"

	"github.com/pion/webrtc/v4"
)

const (
	addGamepad    = `{"message":"gamepadChanged","gamepadIndex":0,"wasAdded":true}`
	removeGamepad = `{"message":"gamepadChanged","gamepadIndex":0,"wasAdded":false}`
)

const (
	Nexus uint16 = 2 << iota
	Menu
	View
	A
	B
	X
	Y
	DPadUp
	DPadDown
	DPadLeft
	DPadRight
	LeftShoulder
	RightShoulder
	LeftThumb
	RightThumb
)

// GamepadState uses wire coordinates. Up and right are positive.
type GamepadState struct {
	Buttons                                          uint16
	LeftThumbX, LeftThumbY, RightThumbX, RightThumbY int16
	LeftTrigger, RightTrigger                        uint16
}

func encodeGamepad(b *[38]byte, sequence uint32, elapsed time.Duration, s GamepadState) {
	le := binary.LittleEndian
	le.PutUint16(b[:], 2)
	le.PutUint32(b[2:], sequence)
	le.PutUint64(b[6:], math.Float64bits(float64(elapsed)/float64(time.Millisecond)))
	b[14], b[15] = 1, 0 // One frame, controller 0.
	le.PutUint16(b[16:], s.Buttons)
	le.PutUint16(b[18:], uint16(max(-32767, s.LeftThumbX)))
	le.PutUint16(b[20:], uint16(max(-32767, s.LeftThumbY)))
	le.PutUint16(b[22:], uint16(max(-32767, s.RightThumbX)))
	le.PutUint16(b[24:], uint16(max(-32767, s.RightThumbY)))
	le.PutUint16(b[26:], s.LeftTrigger)
	le.PutUint16(b[28:], s.RightTrigger)
	le.PutUint32(b[30:], 1)
	binary.BigEndian.PutUint32(b[34:], 1) // Greenlight VirtualPhysicality
}

var errInputNotReady = errors.New("Xbox 输入通道尚未就绪")

// SetGamepadAttached toggles local virtual gamepad forwarding.
// Like native KBM, remote attachment is announced once per session so toggling
// back to the laptop only sends a neutral zero frame and stays purely local.
func (p *Peer) SetGamepadAttached(attached bool) error {
	c := &p.channels
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.attached == attached {
		return nil
	}
	if !c.configured || attached && p.pc != nil && p.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
		return errInputNotReady
	}
	if attached {
		wasRemote := c.remoteAttached
		if !wasRemote {
			if err := c.send("control", []byte(addGamepad)); err != nil {
				return err
			}
			c.remoteAttached = true
		}
		if err := p.sendFrameLocked(GamepadState{}); err != nil {
			if !wasRemote {
				c.remoteAttached = false
				return errors.Join(err, c.send("control", []byte(removeGamepad)))
			}
			return err
		}
		c.attached = true
		return nil
	}
	c.attached = false
	return p.sendFrameLocked(GamepadState{})
}

func (p *Peer) SendGamepad(state GamepadState) error {
	c := &p.channels
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.attached {
		return errInputNotReady
	}
	return p.sendFrameLocked(state)
}

func (p *Peer) sendFrameLocked(state GamepadState) error {
	c := &p.channels
	c.sequence++ // ClientMetadata used sequence zero.
	encodeGamepad(&c.frame, c.sequence, time.Since(c.start), state)
	if err := c.send("input", c.frame[:]); err != nil {
		return err
	}
	p.Stats.GamepadPacketsSent.Add(1)
	return nil
}
