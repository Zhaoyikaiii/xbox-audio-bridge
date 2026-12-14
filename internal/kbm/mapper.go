package kbm

import (
	"math"

	"xbox-audio-bridge/internal/config"
	"xbox-audio-bridge/internal/rtc"
)

type Mapper struct {
	held           [256]bool
	sensitivity    float64
	dx, dy, vx, vy float64
	decaying       bool
}

func NewMapper(sensitivity float64) *Mapper {
	return &Mapper{sensitivity: config.ClampSensitivity(sensitivity)}
}

func (m *Mapper) Reset() rtc.GamepadState {
	*m = Mapper{sensitivity: m.sensitivity}
	return rtc.GamepadState{}
}

// Key also takes mouse button VKs. Keep aliases independent on release.
func (m *Mapper) Key(vk uint32, down bool) bool {
	if vk >= 256 || m.held[vk] == down {
		return false
	}
	m.held[vk] = down
	return true
}

func (m *Mapper) Move(dx, dy int32) {
	m.dx += float64(dx)
	m.dy -= float64(dy) // Raw Input Y increases downwards.
}

func axis(positive, negative bool) int16 {
	if positive == negative {
		return 0
	}
	if positive {
		return 32767
	}
	return -32767
}

// Step consumes one 8 ms sample. A radial response preserves fine movements,
// then saturates at unit length. Leave one short tail sample after motion.
func (m *Mapper) Step() rtc.GamepadState {
	k := &m.held
	s := rtc.GamepadState{LeftThumbX: axis(k['D'], k['A']), LeftThumbY: axis(k['W'], k['S'])}
	if s.LeftThumbX != 0 && s.LeftThumbY != 0 {
		s.LeftThumbX = int16(math.Round(float64(s.LeftThumbX) / math.Sqrt2))
		s.LeftThumbY = int16(math.Round(float64(s.LeftThumbY) / math.Sqrt2))
	}
	if r := math.Hypot(m.dx, m.dy); r > 0 {
		strength := min(1, math.Pow(r*m.sensitivity/32, .82))
		scale := 32767 * strength / r
		x, y := m.dx*scale, m.dy*scale
		if m.vx*x+m.vy*y > 0 {
			x, y = .8*x+.2*m.vx, .8*y+.2*m.vy
		}
		m.vx, m.vy = x, y
		m.dx, m.dy = 0, 0
		m.decaying = false
	} else if !m.decaying {
		m.vx *= .25
		m.vy *= .25
		m.decaying = true
	} else {
		m.vx, m.vy = 0, 0
	}
	s.RightThumbX = int16(math.Round(m.vx))
	s.RightThumbY = int16(math.Round(m.vy))
	if k[MouseLeft] {
		s.RightTrigger = 65535
	}
	if k[MouseRight] {
		s.LeftTrigger = 65535
	}
	set := func(bit uint16, on bool) {
		if on {
			s.Buttons |= bit
		}
	}
	set(rtc.DPadLeft, k[37])
	set(rtc.DPadUp, k[38])
	set(rtc.DPadRight, k[39])
	set(rtc.DPadDown, k[40])
	set(rtc.RightThumb, k[MouseMiddle] || k['G'])
	set(rtc.A, k[32] || k[13])
	set(rtc.B, k['C'] || k[8] || k[LeftCtrl])
	set(rtc.X, k['R'] || k['F'])
	set(rtc.Y, k['Y'] || k['T'] || k['1'])
	set(rtc.LeftShoulder, k['Q'] || k[MouseX1])
	set(rtc.RightShoulder, k['E'] || k[MouseX2])
	set(rtc.LeftThumb, k[LeftShift])
	set(rtc.Menu, k[27])
	set(rtc.View, k[9])
	set(rtc.Nexus, k[36] || k[123])
	return s
}
