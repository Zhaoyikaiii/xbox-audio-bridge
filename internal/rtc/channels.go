package rtc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/pion/webrtc/v4"
)

// ErrConsoleDisconnected indicates the Xbox console explicitly ended the remote session.
var ErrConsoleDisconnected = errors.New("console ended the stream")

const handshake = `{"type":"Handshake","version":"messageV1","id":"be0bfc6d-1e83-4c8a-90ed-fa8601c5a179","cv":"0"}`

var authorization = []string{
	`{"message":"authorizationRequest","accessKey":"4BDB3609-C1F1-4195-9B37-FEFF45DA8B8E"}`,
	// Greenlight's add/remove notifications end with no remote gamepad.
	addGamepad, removeGamepad,
}

var settings = []struct{ path, content string }{
	{"/streaming/systemUi/configuration", `{"version":[0,2,0],"systemUis":[]}`},
	{"/streaming/properties/clientappinstallidchanged", `{"clientAppInstallId":"c97d7ee0-73b2-4239-bf1d-9d805a338429"}`},
	{"/streaming/characteristics/orientationchanged", `{"orientation":0}`},
	{"/streaming/characteristics/touchinputenabledchanged", `{"touchInputEnabled":false}`},
	{"/streaming/characteristics/clientdevicecapabilities", `{}`},
	{"/streaming/characteristics/dimensionschanged", `{"horizontal":1920,"vertical":1080,"preferredWidth":1280,"preferredHeight":720,"safeAreaLeft":0,"safeAreaTop":0,"safeAreaRight":1920,"safeAreaBottom":1080,"supportsCustomResolution":true}`},
}

type message struct {
	Type    string `json:"type"`
	Content string `json:"content"`
	ID      string `json:"id"`
	Target  string `json:"target,omitempty"`
	CV      string `json:"cv"`
}

func metadata(elapsed time.Duration) []byte {
	b := make([]byte, 15)
	binary.LittleEndian.PutUint16(b, 8) // ClientMetadata, sequence zero
	binary.LittleEndian.PutUint64(b[6:], math.Float64bits(float64(elapsed)/float64(time.Millisecond)))
	b[14] = 1
	return b
}

// Different SCTP streams can open in any order, even after HandshakeAck.
type channels struct {
	mu                              sync.Mutex
	start                           time.Time
	control, input, ack, configured bool
	send                            func(string, []byte) error
	attached                        bool
	nativeAttached                  bool
	remoteAttached                  bool
	sequence                        uint32
	frame                           [38]byte
	mouseFrame                      [33]byte
	keyFrame                        [18]byte
}

func (c *channels) opened(label string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch label {
	case "message":
		return c.send(label, []byte(handshake))
	case "control":
		c.control = true
	case "input":
		c.input = true
	}
	return c.configure()
}

func (c *channels) sendMessage(m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return c.send("message", b)
}

func (c *channels) configure() error {
	if c.configured || !c.ack || !c.control || !c.input {
		return nil
	}
	for _, data := range authorization {
		if err := c.send("control", []byte(data)); err != nil {
			return err
		}
	}
	if err := c.send("input", metadata(time.Since(c.start))); err != nil {
		return err
	}
	for _, s := range settings {
		if err := c.sendMessage(message{Type: "Message", Target: s.path, ID: uuid.NewString(), Content: s.content}); err != nil {
			return err
		}
	}
	c.configured = true
	return nil
}

func (c *channels) receive(b []byte) error {
	var m message
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("message channel: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch m.Type {
	case "HandshakeAck":
		c.ack = true
		return c.configure()
	case "TransactionStart", "Message":
		switch m.Target {
		case "/streaming/sessionLifetimeManagement/serverInitiatedDisconnect":
			if err := c.sendMessage(message{Type: "TransactionComplete", ID: m.ID, Content: `""`}); err != nil {
				return err
			}
			return ErrConsoleDisconnected
		case "/streaming/systemUi/messages/ShowMessageDialog":
			// Never automatically confirm remote dialogs.
			return c.sendMessage(message{Type: "TransactionComplete", ID: m.ID, Content: `{"Result":1}`})
		}
	}
	return nil
}

func (p *Peer) createChannels() error {
	dc := make(map[string]*webrtc.DataChannel)
	c := &p.channels
	c.start = time.Now()
	c.send = func(label string, b []byte) error {
		// Greenlight uses TextEncoder: even JSON is a binary SCTP message.
		return dc[label].Send(b)
	}
	for _, spec := range []struct{ label, protocol string }{{"chat", "chatV1"}, {"control", "controlV1"}, {"input", "1.0"}, {"message", "messageV1"}} {
		ordered := true
		d, err := p.pc.CreateDataChannel(spec.label, &webrtc.DataChannelInit{Ordered: &ordered, Protocol: &spec.protocol})
		if err != nil {
			return err
		}
		dc[spec.label] = d
		d.OnOpen(func() {
			p.log("channel open: %s", spec.label)
			p.fail(c.opened(spec.label))
		})
		switch spec.label {
		case "input":
			// Losing only the optional input stream need not restart audio.
			d.OnClose(p.inputLost)
			d.OnError(func(error) { p.inputLost() })
		case "message", "control":
			d.OnClose(func() { p.fail(fmt.Errorf("%s channel closed", spec.label)) })
			d.OnError(p.fail)
		}
	}
	dc["message"].OnMessage(func(m webrtc.DataChannelMessage) { p.fail(c.receive(m.Data)) })
	dc["control"].OnMessage(func(m webrtc.DataChannelMessage) {
		var v struct{ Message string }
		if json.Unmarshal(m.Data, &v) == nil && v.Message != "" {
			p.log("control: %q", v.Message)
		}
	})
	return nil
}
