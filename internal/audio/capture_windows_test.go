package audio

import (
	"encoding/binary"
	"math"
	"os"
	"testing"
	"time"

	"github.com/moutend/go-wca/pkg/wca"
)

// Explicit opt-in for a local hardware check. Never store or transmit PCM.
func TestCaptureHardware(t *testing.T) {
	if os.Getenv("XBOX_TEST_CAPTURE") != "1" {
		t.Skip("set XBOX_TEST_CAPTURE=1 to exercise the default microphone")
	}
	for i := 0; i < 2; i++ {
		c, err := OpenCapture(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		select {
		case _, ok := <-c.Frames():
			if !ok {
				t.Fatal("missing capture frame", c.Close())
			}
		case <-time.After(3 * time.Second):
			t.Fatal("capture timeout", c.Close())
		}
		start := time.Now()
		if err = c.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("received 960 samples, released capture in %v", time.Since(start))
		if err = c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInputDevices(t *testing.T) {
	ds, err := InputDevices()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d active capture endpoints", len(ds))
	for i, d := range ds {
		t.Logf("[%d] %s default=%v", d.Index, d.Name, d.Default)
		if d.Index != i+1 || d.ID == "" || d.Name == "" {
			t.Fatal(d)
		}
	}
	if c, err := OpenCapture(t.Context(), "nonexistent-mic-5a19e99e"); err == nil {
		c.Close()
		t.Fatal("opened nonexistent mic")
	}
}

func TestCaptureFrames(t *testing.T) {
	for _, rate := range []int{16000, 44100, 48000, 96000} {
		cv, err := mixConverter(&wca.WAVEFORMATEX{WFormatTag: 3, NChannels: 2, NSamplesPerSec: uint32(rate), NBlockAlign: 8, WBitsPerSample: 32})
		if err != nil {
			t.Fatal(err)
		}
		n := rate / 50
		b := make([]byte, 8*n)
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint32(b[8*i:], math.Float32bits(.75))
			binary.LittleEndian.PutUint32(b[8*i+4:], math.Float32bits(-.25))
		}
		out := make(chan Frame, 3)
		cv.push(b[:808], 101, out)
		cv.push(b[808:], n-101, out)
		cv.push(nil, n*2, out)
		if len(out) != 3 || cv.used != 0 {
			t.Fatalf("%d: %d frames + %d samples", rate, len(out), cv.used)
		}
		if f := <-out; f[500] != 8192 {
			t.Fatal(rate, f[500])
		}
		<-out
		if f := <-out; f != (Frame{}) {
			t.Fatal("silent packet")
		}
	}
}
