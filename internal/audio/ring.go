// Package audio bridges decoded 48 kHz stereo PCM to the Windows render thread.
package audio

import (
	"math"
	"sync"
	"sync/atomic"
)

const Rate = 48000
const Channels = 2

type Levels struct {
	volume atomic.Uint32
	muted  atomic.Bool
}

func (l *Levels) Set(v float32)   { l.volume.Store(math.Float32bits(max(0, min(v, 2)))) }
func (l *Levels) Volume() float32 { return math.Float32frombits(l.volume.Load()) }
func (l *Levels) Toggle() bool    { v := !l.muted.Load(); l.muted.Store(v); return v }
func (l *Levels) Muted() bool     { return l.muted.Load() }
func (l *Levels) SetMuted(v bool) { l.muted.Store(v) }
func (l *Levels) target() float32 {
	if l.muted.Load() {
		return 0
	}
	return l.Volume()
}

type BufferStats struct {
	BufferedMS               float64
	DroppedFrames, Underruns uint64
}

type Ring struct {
	mu                 sync.Mutex
	data               []int16
	head, used         int
	playing            bool
	dropped, underruns uint64
	levels             *Levels
	gain               float32 // owned by the sole consumer
}

func NewRing(ms int, levels *Levels) *Ring {
	return &Ring{data: make([]int16, Rate/1000*ms*Channels), levels: levels, gain: levels.target()}
}

// Push never waits for free space. All positions are interleaved samples.
func (r *Ring) Push(p []int16) {
	p = p[:len(p)&^1]
	r.mu.Lock()
	defer r.mu.Unlock()
	size := len(r.data)
	overflow := max(0, r.used+len(p)-size)
	r.dropped += uint64(overflow / Channels)
	if len(p) >= size {
		copy(r.data, p[len(p)-size:])
		r.head, r.used = 0, size
		return
	}
	r.head = (r.head + overflow) % size
	r.used -= overflow
	tail := (r.head + r.used) % size
	n := copy(r.data[tail:], p)
	copy(r.data, p[n:])
	r.used += len(p)
}

func (r *Ring) Stats() BufferStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return BufferStats{float64(r.used) / (Rate * Channels / 1000), r.dropped, r.underruns}
}

// Don't queue extra silence while waiting for the next packet. Count only
// the frames needed until the next device event, plus any available PCM.
func (r *Ring) request(minimum, maximum uint32) uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.playing && r.used < len(r.data)/2 {
		return minimum
	}
	return min(maximum, max(minimum, uint32(r.used/Channels)))
}

// Only the two copies and index updates contend with the decoder. Re-prime
// after starvation so brief arrival jitter doesn't cause repeated gaps.
func (r *Ring) pop(dst []int16) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.playing && r.used < len(r.data)/2 {
		return 0
	}
	r.playing = true
	n := min(len(dst), r.used)
	first := copy(dst[:n], r.data[r.head:])
	copy(dst[first:n], r.data[:n-first])
	r.head = (r.head + n) % len(r.data)
	r.used -= n
	if n < len(dst) {
		r.underruns++
		r.playing = false
	}
	return n
}

// Render ramps gain over 5 ms per unit and limits boosted peaks with a
// continuous soft knee. Unity gain preserves the original samples exactly.
func (r *Ring) Render(out []float32, scratch []int16) {
	n := r.pop(scratch[:len(out)])
	clear(out[n:])
	target := r.levels.target()
	const step = float32(1.0 / (Rate / 200))
	for i := 0; i < n; i += 2 {
		r.gain += max(-step, min(step, target-r.gain))
		scale := r.gain / 32768
		knee := 1 - min(float32(.1), max(float32(0), r.gain-1))
		out[i] = limit(float32(scratch[i])*scale, knee)
		out[i+1] = limit(float32(scratch[i+1])*scale, knee)
	}
}

func limit(x, knee float32) float32 {
	if x >= -knee && x <= knee {
		return x
	}
	magnitude := max(x, -x)
	delta := magnitude - knee
	compressed := knee + (1-knee)*delta/(1-knee+delta)
	if x < 0 {
		return -compressed
	}
	return compressed
}
