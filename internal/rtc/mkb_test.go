package rtc

import (
	"encoding/binary"
	"math"
	"testing"
	"time"
)

func TestEncodeNativeMouseAndKeyboard(t *testing.T) {
	var mb [33]byte
	encodeMouse(&mb, 7, 12500*time.Microsecond, MouseState{
		X: -14, Y: 28, WheelX: 0, WheelY: 120, Buttons: MouseButtonLeft | MouseButtonRight, Relative: 0,
	})
	le := binary.LittleEndian
	if le.Uint16(mb[0:2]) != 32 || le.Uint32(mb[2:6]) != 7 || math.Float64frombits(le.Uint64(mb[6:14])) != 12.5 {
		t.Fatalf("bad mouse header: %x", mb[:14])
	}
	if mb[14] != 1 || int32(le.Uint32(mb[15:19])) != -14 || int32(le.Uint32(mb[19:23])) != 28 ||
		int32(le.Uint32(mb[23:27])) != 0 || int32(le.Uint32(mb[27:31])) != 120 ||
		mb[31] != 3 || mb[32] != 0 {
		t.Fatalf("bad mouse payload: %x", mb[14:])
	}

	var kb [18]byte
	encodeKeyboard(&kb, 8, 15*time.Millisecond, KeyEvent{Pressed: true, KeyCode: 0x57})
	if le.Uint16(kb[0:2]) != 64 || le.Uint32(kb[2:6]) != 8 || math.Float64frombits(le.Uint64(kb[6:14])) != 15 {
		t.Fatalf("bad keyboard header: %x", kb[:14])
	}
	if kb[14] != 1 || kb[15] != 2 || kb[16] != 1 || kb[17] != 0x57 {
		t.Fatalf("bad keyboard payload: %x", kb[14:])
	}

	encodeKeyboard(&kb, 9, 20*time.Millisecond, KeyEvent{Pressed: false, KeyCode: 0x10})
	if kb[16] != 0 || kb[17] != 0x10 {
		t.Fatalf("bad keyup payload: %x", kb[14:])
	}
}

func TestNativeKBMStickyRemoteAttachment(t *testing.T) {
	p := new(Peer)
	p.channels.configured = true
	p.channels.start = time.Now().Add(-time.Millisecond)
	var controlCalls []string
	p.channels.send = func(label string, b []byte) error {
		if label == "control" {
			controlCalls = append(controlCalls, string(b))
		}
		return nil
	}
	for _, on := range []bool{true, false, true, false, true, false} {
		if err := p.SetNativeKBMAttached(on); err != nil {
			t.Fatal(err)
		}
	}
	if len(controlCalls) != 1 || controlCalls[0] != addGamepad {
		t.Fatalf("expected exactly one remote addGamepad across local toggles, got %v", controlCalls)
	}
}
