package audio

import (
	"context"
	"testing"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

func TestWASAPI(t *testing.T) {
	ds, err := Devices()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		t.Logf("[%d] %s default=%v", d.Index, d.Name, d.Default)
	}
	if len(ds) == 0 {
		t.Skip("no Windows render endpoints")
	}
	d, err := Select(ds, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	ring := NewRing(30, &Levels{})
	ring.Push(make([]int16, 1920))
	started := false
	err = Play(ctx, d, ring, func(info string) {
		started = true
		t.Log("Started silent stream:", info)
		time.AfterFunc(150*time.Millisecond, cancel)
	})
	if err != nil || !started || ring.Stats().BufferedMS != 0 {
		t.Fatalf("render event did not drain silent PCM, started=%v stats=%+v err=%v", started, ring.Stats(), err)
	}
}

func TestMixFormat(t *testing.T) {
	var raw [10]uint32
	f := (*wca.WAVEFORMATEX)(unsafe.Pointer(&raw[0]))
	*f = wca.WAVEFORMATEX{WFormatTag: 3, NChannels: 2, NSamplesPerSec: 48000, NBlockAlign: 8, WBitsPerSample: 32}
	if !nativeFloat(f) {
		t.Fatal("plain float format")
	}
	f.WFormatTag = 0xfffe
	f.CbSize = 22
	*(*ole.GUID)(unsafe.Pointer(&raw[6])) = *ole.NewGUID("{00000003-0000-0010-8000-00AA00389B71}")
	if !nativeFloat(f) {
		t.Fatal("extensible format")
	}
	f.NSamplesPerSec = 44100
	if nativeFloat(f) {
		t.Fatal("sample-rate conversion required")
	}
	f.NSamplesPerSec = 48000
	raw[6] = 1
	if nativeFloat(f) {
		t.Fatal("PCM subformat must not be treated as float")
	}
}

func TestRing(t *testing.T) {
	l := &Levels{}
	l.Set(1)
	r := NewRing(30, l)
	block := make([]int16, 1920)
	for i := range block {
		block[i] = int16(i)
	}
	r.Push(block)
	r.Push(block)
	s := r.Stats()
	if s.BufferedMS != 30 || s.DroppedFrames != 480 {
		t.Fatal(s)
	}
	out := make([]float32, 3000)
	for i := range out {
		out[i] = 1
	}
	r.Render(out, make([]int16, len(out)))
	if out[0] != 960.0/32768 || out[960] != 0 || out[2879] != 1919.0/32768 || out[2880] != 0 || r.Stats().Underruns != 1 {
		t.Fatal("wrap, drop or silence failure")
	}
	r.Push(make([]int16, 9600))
	if r.Stats().BufferedMS != 30 || r.Stats().DroppedFrames != 3840 {
		t.Fatal(r.Stats())
	}
}

func TestPlaybackAllocations(t *testing.T) {
	l := &Levels{}
	l.Set(1)
	r := NewRing(30, l)
	var pcm, scratch [1920]int16
	var out [1920]float32
	allocs := testing.AllocsPerRun(500, func() {
		r.Push(pcm[:])
		r.Render(out[:], scratch[:])
	})
	if allocs != 0 {
		t.Fatalf("allocations per playback frame: %g", allocs)
	}
}

func TestVolumeMute(t *testing.T) {
	l := &Levels{}
	l.Set(2)
	r := NewRing(20, l)
	b := make([]int16, 1920)
	for i := range b {
		b[i] = 16384
	}
	b[0], b[1], b[2] = 32767, -32768, 8192
	dst := make([]float32, len(b))
	r.Push(b)
	r.Render(dst, b)
	if dst[0] > .99999 || dst[0] < .95 || dst[1] < -1 || dst[1] > -.95 || dst[2] != .5 {
		t.Fatal(dst[:3])
	}
	l.Toggle()
	r.Push(b)
	r.Render(dst, b)
	if dst[0] == 0 || dst[1919] != 0 {
		t.Fatal("mute ramp")
	}
	l.Toggle()
	l.Set(.5)
	r.Push(b)
	r.Render(dst, b)
	if dst[1919] != .25 {
		t.Fatal("unmute gain")
	}
}

func TestDeviceCadence(t *testing.T) {
	// Simulate 20 ms packets on the tested 12 ms endpoint. Initially the
	// next packet may arrive between callbacks. After priming, no steady
	// stream should be broken up with periodic silence or drop frames.
	const period, reserve, capacity = 576, 672, 1266
	for phase := 0; phase < 20; phase++ {
		r := NewRing(30, &Levels{})
		packet := make([]int16, 1920)
		out := make([]float32, capacity*2)
		scratch := make([]int16, len(out))
		padding := uint32(reserve)
		var warm BufferStats
		for ms := 0; ms < 3000; ms++ {
			if ms%20 == phase {
				r.Push(packet)
			}
			if ms%12 != 0 {
				continue
			}
			if padding < period {
				t.Fatal("missed endpoint deadline")
			}
			padding -= period
			n := r.request(reserve-min(reserve, padding), capacity-padding)
			r.Render(out[:2*n], scratch)
			padding += n
			if ms == 600 {
				warm = r.Stats()
			}
		}
		got := r.Stats()
		if got.DroppedFrames != warm.DroppedFrames || got.Underruns != warm.Underruns {
			t.Fatalf("phase %d, %+v -> %+v", phase, warm, got)
		}
	}
}
