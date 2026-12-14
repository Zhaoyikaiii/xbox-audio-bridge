package rtc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"xbox-audio-bridge/internal/audio"
)

func TestGamepadEncoding(t *testing.T) {
	s := GamepadState{Nexus | Menu | A | X | DPadUp | DPadRight | LeftShoulder | RightThumb, -32767, 32767, 0x1234, -2, 0x123, 65535}
	var b [38]byte
	encodeGamepad(&b, 0x04030201, 3500*time.Microsecond, s)
	want := [38]byte{2, 0, 1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 12, 64, 1, 0,
		0x56, 0x99, 1, 128, 255, 127, 0x34, 0x12, 254, 255, 0x23, 1, 255, 255,
		1, 0, 0, 0, 0, 0, 0, 1}
	if b != want {
		t.Fatalf("got %x want %x", b, want)
	}
	p := new(Peer)
	p.channels.attached = true
	p.channels.start = time.Now()
	p.channels.send = func(_ string, data []byte) error {
		if &data[0] != &p.channels.frame[0] {
			t.Fatal("buffer not reused")
		}
		return nil
	}
	if n := testing.AllocsPerRun(1000, func() { _ = p.SendGamepad(s) }); n != 0 {
		t.Fatal("allocations per report", n)
	}
}

func TestGamepadAttachment(t *testing.T) {
	p := new(Peer)
	c := &p.channels
	c.start = time.Now().Add(-time.Millisecond)
	var calls []string
	var fail bool
	c.send = func(label string, b []byte) error {
		calls = append(calls, label+":"+string(b))
		if label == "input" && fail {
			return errors.New("closed")
		}
		return nil
	}
	if p.SetGamepadAttached(true) == nil || p.SendGamepad(GamepadState{}) == nil || len(calls) != 0 {
		t.Fatal("premature input")
	}
	c.configured = true
	for _, on := range []bool{false, true, true, false, false} {
		if err := p.SetGamepadAttached(on); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 3 || calls[0] != `control:{"message":"gamepadChanged","gamepadIndex":0,"wasAdded":true}` {
		t.Fatal(calls)
	}
	for i := 1; i <= 2; i++ {
		if calls[i][:6] != "input:" {
			t.Fatal(calls)
		}
		checkFrame(t, []byte(calls[i][6:]), uint32(i), GamepadState{})
	}
	// Re-enabling after local pause must not re-send gamepadChanged on control.
	before := len(calls)
	if err := p.SetGamepadAttached(true); err != nil {
		t.Fatal(err)
	}
	if len(calls) != before+1 || calls[before][:6] != "input:" {
		t.Fatalf("unexpected control traffic on re-enable: %v", calls[before:])
	}
	fail = true
	if p.SetGamepadAttached(false) == nil || c.attached {
		t.Fatal("must still mark locally detached")
	}
	// First-time attach rollback test on a fresh peer.
	p2 := new(Peer)
	p2.channels.configured = true
	p2.channels.start = time.Now().Add(-time.Millisecond)
	var calls2 []string
	p2.channels.send = func(label string, b []byte) error {
		calls2 = append(calls2, label+":"+string(b))
		if label == "input" {
			return errors.New("closed")
		}
		return nil
	}
	if p2.SetGamepadAttached(true) == nil || p2.channels.attached || p2.channels.remoteAttached || calls2[len(calls2)-1] != "control:"+removeGamepad {
		t.Fatal("failed first attach must roll back", calls2)
	}
}

func checkFrame(t *testing.T, b []byte, seq uint32, s GamepadState) {
	t.Helper()
	var want [38]byte
	encodeGamepad(&want, seq, 0, s)
	if len(b) != 38 || !bytes.Equal(b[:6], want[:6]) || !bytes.Equal(b[14:], want[14:]) || binary.LittleEndian.Uint64(b[6:]) == 0 {
		t.Fatalf("frame %d: %x", seq, b)
	}
}

func TestLocalGamepadDelivery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	pc, err := newConnection()
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	control, input := make(chan []byte, 8), make(chan []byte, 8)
	pc.OnDataChannel(func(d *webrtc.DataChannel) {
		d.OnMessage(func(m webrtc.DataChannelMessage) {
			if m.IsString {
				t.Error("expected binary SCTP")
			}
			switch d.Label() {
			case "message":
				if string(m.Data) == handshake {
					if err := d.Send([]byte(`{"type":"HandshakeAck"}`)); err != nil {
						t.Error(err)
					}
				}
			case "input":
				input <- m.Data
			case "control":
				control <- m.Data
			}
		})
	})
	p, err := New(audio.NewRing(30, &audio.Levels{}), func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err = p.Connect(ctx, &localConsole{pc: pc, done: make(chan struct{})}); err != nil {
		t.Fatal(err)
	}
	read := func(ch chan []byte) []byte {
		t.Helper()
		select {
		case b := <-ch:
			return b
		case err := <-p.Errors:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return nil
	}
	for _, s := range authorization {
		if got := string(read(control)); got != s {
			t.Fatal(got)
		}
	}
	if b := read(input); len(b) != 15 || b[0] != 8 || p.Stats.GamepadPacketsSent.Load() != 0 {
		t.Fatal("handshake", b)
	}
	s := GamepadState{Buttons: B | View | RightShoulder, RightTrigger: 65535, LeftThumbY: -32767}
	if err = p.SetGamepadAttached(true); err != nil {
		t.Fatal(err)
	}
	if err = p.SendGamepad(s); err != nil {
		t.Fatal(err)
	}
	if err = p.SetGamepadAttached(false); err != nil {
		t.Fatal(err)
	}
	if p.SendGamepad(s) == nil || p.Stats.GamepadPacketsSent.Load() != 3 {
		t.Fatal("report while off")
	}
	if string(read(control)) != addGamepad {
		t.Fatal("missing initial attach")
	}
	// Re-attaching after local pause must not emit another control message.
	if err = p.SetGamepadAttached(true); err != nil {
		t.Fatal(err)
	}
	if err = p.SetGamepadAttached(false); err != nil {
		t.Fatal(err)
	}
	select {
	case extra := <-control:
		t.Fatalf("unexpected extra control message on local toggle: %s", extra)
	default:
	}
	for i, state := range []GamepadState{{}, s, {}, {}, {}} {
		checkFrame(t, read(input), uint32(i+1), state)
	}
}
