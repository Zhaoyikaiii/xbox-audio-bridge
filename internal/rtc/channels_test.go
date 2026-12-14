package rtc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pion/webrtc/v4"
)

func TestHandshakeOutOfOrder(t *testing.T) {
	var sent []string
	c := channels{start: time.Now(), send: func(k string, b []byte) error { sent = append(sent, k+":"+string(b)); return nil }}
	if err := c.opened("message"); err != nil {
		t.Fatal(err)
	}
	if sent[0] != `message:{"type":"Handshake","version":"messageV1","id":"be0bfc6d-1e83-4c8a-90ed-fa8601c5a179","cv":"0"}` {
		t.Fatal(sent)
	}
	ack := []byte(`{"type":"HandshakeAck"}`)
	if err := c.receive(ack); err != nil {
		t.Fatal(err)
	}
	c.opened("input")
	if len(sent) != 1 {
		t.Fatal("sent before control opened")
	}
	c.opened("control")
	c.receive(ack)
	if len(sent) != 11 {
		t.Fatalf("wrong count %d", len(sent))
	}
	if sent[1] != `control:{"message":"authorizationRequest","accessKey":"4BDB3609-C1F1-4195-9B37-FEFF45DA8B8E"}` ||
		!strings.Contains(sent[2], `"wasAdded":true`) || !strings.Contains(sent[3], `"wasAdded":false`) {
		t.Fatal(sent[1:4])
	}
	meta := []byte(strings.TrimPrefix(sent[4], "input:"))
	if len(meta) != 15 || binary.LittleEndian.Uint16(meta) != 8 || binary.LittleEndian.Uint32(meta[2:]) != 0 || meta[14] != 1 {
		t.Fatal(meta)
	}
	if math.Float64frombits(binary.LittleEndian.Uint64(metadata(3500 * time.Microsecond)[6:])) != 3.5 {
		t.Fatal("wrong clock units")
	}
	for _, wire := range sent[5:] {
		var m message
		if json.Unmarshal([]byte(strings.TrimPrefix(wire, "message:")), &m) != nil || m.Type != "Message" || !json.Valid([]byte(m.Content)) || uuid.Validate(m.ID) != nil || !strings.HasPrefix(m.Target, "/streaming/") {
			t.Fatal(wire)
		}
	}
	if err := c.receive([]byte(`{"type":"TransactionStart","id":"42","target":"/streaming/sessionLifetimeManagement/serverInitiatedDisconnect"}`)); !errors.Is(err, ErrConsoleDisconnected) {
		t.Fatalf("expected ErrConsoleDisconnected, got %v", err)
	}
	if sent[11] != `message:{"type":"TransactionComplete","content":"\"\"","id":"42","cv":""}` {
		t.Fatal(sent[11])
	}
}

func TestTeredoAndLAN(t *testing.T) {
	ip := netip.MustParseAddr("2001:0:1234::8000:ffff:3fff:fdf6")
	out := expandICE([]webrtc.ICECandidateInit{
		{Candidate: "a=candidate:2 1 UDP 2 " + ip.String() + " 5000 typ host"},
		{Candidate: "a=end-of-candidates"},
		{Candidate: "candidate:3 1 UDP 2 2001:db8::1 1234 typ host"},
		{Candidate: "a=candidate:1 1 UDP 5 192.168.1.15 9002 typ host"},
	})
	if len(out) != 4 || !strings.HasPrefix(out[0].Candidate, "candidate:1 ") || !strings.Contains(out[3].Candidate, "192.0.2.9 9002") {
		t.Fatal(out)
	}
}
