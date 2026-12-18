package rtc

import (
	"encoding/base64"
	"math"
	"testing"

	"github.com/pion/interceptor"
	"github.com/tphakala/go-opus/opus"

	"xboxpipe/internal/audio"
)

// Independent gopus v0.2.11 encoder, 48 kHz 20 ms stereo, 64 kbps CBR,
// forced modes (wideband for SILK). Left 440 Hz, right 880 Hz, amplitude .5.
// FinalRange values are from the encoder, not a second decode.
var frames = []struct {
	name    string
	config  byte
	final   uint32
	payload string
}{
	{"SILK", 9, 80943588, "TKR5j+KHYqr6KryCHmtRFqYbk2HYT2pqlb94cXXBpAXclTUHipEFbuuzBVvbypz8shXjpxtT1JmQTsuCPCVLcFjbs3j4gwacz9eIy/V4GA7Vpra2DOnRwvAaWUkC5obPSQ8r/3K8lgNyt2L0f5RdPKn9Fty8FWE29ZaFnN7zfqDRY5gJl6dCFgom9E/YtIlwMObKvxCRi/BtgCdpc0fUUA=="},
	{"Hybrid", 15, 66765568, "fKR5k2+R4qqpxIMnmimxDKYsmQhdWBEh22P+R63hFI5qXIounuFCsZ6waYPywtwaXOEzHrQPghSnrl4G4J6degB/3ryFx1AhWuWwpJuOCgHcwRrbB/EvifnCNaawFqGCXHFbhb7S1RrpW/Og9w5X+upfq6zBbSrcSA84FJ5F0hptgJbY/66fuiydeQNJNywBzF43mawU/kCDTrM6mnh67Q=="},
	{"CELT", 31, 1318870528, "/H79SFJ63zpb2oLPMYrqTDbvDtH58iE3cE3arqUvfZEp6WoeUoHkfhx/ZQluX+k3HWwrGXQddAt81ybLgz3sauVeSb4M8opzmGe8/Ty/XGfmh5I3HI7eCiz2l5CFIq8GHgUOZQg35/vE61vEFXUoy5eW6LtEFKC5Fomm1LpqcnJDsBHp40q7C1ZlpeL7RzU3dl/cP5mv0CT7tIUdQBU9Lg=="},
}

func TestOpusStereo48k(t *testing.T) {
	for _, f := range frames {
		t.Run(f.name, func(t *testing.T) {
			b, err := base64.StdEncoding.DecodeString(f.payload)
			if err != nil || b[0]>>3 != f.config || b[0]&4 == 0 {
				t.Fatal("incorrect TOC or fixture", err)
			}
			d, err := opus.NewDecoder(audio.Rate, audio.Channels)
			if err != nil {
				t.Fatal(err)
			}
			levels := &audio.Levels{}
			levels.Set(1)
			s := stream{decoder: d, ring: audio.NewRing(30, levels), stats: &Counters{}}
			s.packet(1, b)
			n := d.LastPacketDuration()
			if n != 960 || d.FinalRange() != f.final || s.ring.Stats().BufferedMS != 20 {
				t.Fatalf("samples %d, final range %d, buffer %+v", n, d.FinalRange(), s.ring.Stats())
			}
			// Check the interleaved samples sent to the device, including the
			// playback queue and gain stage, for duplication or swapped channels.
			out := make([]float32, 2*n)
			s.ring.Render(out, make([]int16, len(out)))
			power := func(channel int, hz float64) float64 {
				var re, im float64
				for i := 360; i < n; i++ {
					x := float64(out[2*i+channel]) * 32768
					a := 2 * math.Pi * float64(i) * hz / 48000
					re += x * math.Cos(a)
					im += x * math.Sin(a)
				}
				return math.Hypot(re, im)
			}
			for ch, hz := range []float64{440, 880} {
				want, other := power(ch, hz), power(ch, 1320-hz)
				if want < 100000 || want < other*1.5 {
					t.Fatalf("channel %d: tone %.0f vs other %.0f", ch, want, other)
				}
			}
		})
	}
}

func TestSequenceWrapLossAndLate(t *testing.T) {
	d, _ := opus.NewDecoder(48000, 2)
	b, _ := base64.StdEncoding.DecodeString(frames[2].payload)
	s := stream{decoder: d, ring: audio.NewRing(100, &audio.Levels{}), stats: &Counters{}}
	for _, i := range []uint16{65535, 0, 2, 1, 2} {
		s.packet(i, b)
	}
	if s.stats.Decoded.Load() != 3 || s.stats.Lost.Load() != 1 || s.stats.Late.Load() != 2 || s.ring.Stats().BufferedMS != 80 {
		t.Fatal(s.ring.Stats())
	}
}

func TestRTPHeaderReuse(t *testing.T) {
	var h headerCache
	reader := h.BindRemoteStream(nil, interceptor.RTPReaderFunc(func(b []byte, a interceptor.Attributes) (int, interceptor.Attributes, error) {
		b[0] = 128
		b[3]++
		return 12, a, nil
	}))
	b := make([]byte, mtu)
	calls := testing.AllocsPerRun(1000, func() {
		n, a, err := reader.Read(b, nil)
		if err != nil {
			panic(err)
		}
		header, err := a.GetRTPHeader(b[:n])
		if err != nil || byte(header.SequenceNumber) != b[3] {
			panic("header not refreshed")
		}
	})
	if calls != 0 {
		t.Fatalf("header allocations per packet: %v", calls)
	}
}

func BenchmarkCELTToPCM(b *testing.B) {
	d, err := opus.NewDecoder(48000, 2)
	if err != nil {
		b.Fatal(err)
	}
	data, _ := base64.StdEncoding.DecodeString(frames[2].payload)
	levels := &audio.Levels{}
	levels.Set(1)
	s := stream{decoder: d, ring: audio.NewRing(30, levels), stats: &Counters{}}
	out := make([]float32, 1920)
	scratch := make([]int16, len(out))
	var seq uint16
	b.ReportAllocs()
	for b.Loop() {
		s.packet(seq, data)
		s.ring.Render(out, scratch)
		seq++
	}
	if s.stats.Invalid.Load() != 0 {
		b.Fatal("invalid frame")
	}
}
