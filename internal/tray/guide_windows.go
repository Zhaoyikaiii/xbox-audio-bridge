package tray

import (
	"math"
	"strings"
	"time"
	"unsafe"

	"xboxpipe/internal/bridge"
)

const (
	guideTimer = 1
	sleepHold  = 1500 * time.Millisecond
	guideTap   = 400 * time.Millisecond
)

type guideHold struct {
	start time.Time
	id    string
}

func (h guideHold) matches(s bridge.State) bool {
	return !h.start.IsZero() && s.Status == bridge.Connected && s.ConsoleID == h.id
}

func (h guideHold) progress(now time.Time) float64 {
	if h.start.IsZero() || h.id == "" {
		return 0
	}
	return max(0, min(1, float64(now.Sub(h.start))/float64(sleepHold)))
}

// A deliberate gap between a tap and a hold lets an aborted hold cancel
// without unexpectedly opening the details page.
func (h guideHold) action(s bridge.State, now time.Time, released bool) action {
	if !h.matches(s) {
		return nothing
	}
	if h.progress(now) >= 1 {
		return sleepConsole
	}
	if released && now.Sub(h.start) < guideTap {
		return toggleDetails
	}
	return nothing
}

func (w *window) cancelPress() {
	if !w.drag && w.pressed == nothing {
		return
	}
	w.drag, w.pressed, w.hold = false, nothing, guideHold{}
	if owner, _, _ := getCapture.Call(); owner == w.hwnd {
		releaseCapture.Call()
	}
	invalidate.Call(w.hwnd, 0, 0)
}

func (w *window) advanceGuide(now time.Time, released bool) {
	s := w.ctrl.State()
	h := w.hold
	owner, _, _ := getCapture.Call()
	if !w.visible || w.closing || w.menuOpen || owner != w.hwnd || !h.matches(s) {
		w.cancelPress()
		return
	}
	a := h.action(s, now, released)
	if !released && a == nothing {
		return
	}
	// Clear capture before dispatching. The eventual mouse-up must never
	// issue a second command, even if the console has already responded.
	w.cancelPress()
	if a == sleepConsole {
		w.sendPower(h.id, false)
	} else if a == toggleDetails {
		w.act(toggleDetails)
	}
}

func guideState(s bridge.State) bridge.Status {
	if s.Status == bridge.Error || s.Status == bridge.PowerFailed || (s.Status != bridge.Connected && s.LastError != "") {
		return bridge.Error
	}
	if s.Status == bridge.Connected {
		switch strings.ToLower(s.ConsoleStatus.Power) {
		case "off", "standby", "sleep", "connectedstandby":
			return bridge.Paused
		}
	}
	return s.Status
}

// The guide light follows the streaming session. It never implies that a
// disconnected console is powered off.
type guideLight struct {
	status        bridge.Status
	since         time.Time
	from          float64
	timer         bool
	reducedMotion bool
}

func (l *guideLight) change(status bridge.Status, now time.Time) {
	if status == l.status {
		return
	}
	l.from, _ = l.intensity(now)
	l.status, l.since = status, now
}

func (l *guideLight) intensity(now time.Time) (float64, bool) {
	t := max(0, now.Sub(l.since).Seconds())
	target, duration := 0., .58
	switch l.status {
	case bridge.Connected, bridge.Error:
		target, duration = 1, .38
	}
	if l.reducedMotion || t >= duration || l.from == target {
		return target, false
	}
	u := t / duration
	return l.from + (target-l.from)*u*u*(3-2*u), true
}

func (w *window) animateGuide(on bool) {
	on = on && w.visible && !w.closing
	if on == w.guide.timer {
		return
	}
	if on {
		id, _, _ := setTimer.Call(w.hwnd, guideTimer, 33, 0)
		w.guide.timer = id != 0
	} else {
		killTimer.Call(w.hwnd, guideTimer)
		w.guide.timer = false
	}
}

func (w *window) guideMotionPreference() {
	var enabled int32
	// SPI_GETCLIENTAREAANIMATION
	ok, _, _ := systemParameters.Call(0x1042, 0, uintptr(unsafe.Pointer(&enabled)), 0)
	w.guide.reducedMotion = ok != 0 && enabled == 0
}

// Cache the unlit and lit surfaces at the monitor DPI. A frame blends only
// this small square, without allocating an HICON or repainting the controls.
type guidePixel struct{ off, on uint32 }

func blendGuide(a, b uint32, level float64) uint32 {
	v := uint32(level*256 + .5)
	u := 256 - v
	rb := ((a&0xff00ff)*u + (b&0xff00ff)*v) >> 8 & 0xff00ff
	g := ((a&0xff00)*u + (b&0xff00)*v) >> 8 & 0xff00
	return rb | g
}

func guideSample(x, y float64) guidePixel {
	d := math.Sqrt(x*x + y*y)
	up := .5 - y/42
	switch {
	case d < 17.5:
		// Reuse the tray emblem as the opaque inlay of the translucent key.
		if emblem(x/17.5, y/17.5, normal) == 0xffffff {
			return guidePixel{0x101215, 0x101417}
		}
		off := blendGuide(0x303337, 0x64696c, up)
		on := blendGuide(0xe5f2ef, 0xffffff, min(1, up+.34))
		if d > 16.5 {
			off = blendGuide(off, 0x151719, .45)
			on = blendGuide(on, 0xbad9d2, .36)
		}
		return guidePixel{off, on}
	case d < 19.3:
		return guidePixel{0x0b0d0e, blendGuide(0x10161a, 0x394744, up)}
	case d < 20.3:
		return guidePixel{blendGuide(0x45494b, 0x131517, up), blendGuide(0x71817b, 0x384442, up)}
	default:
		// A narrow reflection at the rim falls off into a soft green halo.
		dist := d - 20.3
		a := .34*math.Exp(-dist/1.8) + .19*math.Exp(-dist*dist/38)
		return guidePixel{base, blendGuide(base, 0xb6f5d8, a)}
	}
}

func guideRect(dpi int32) rect {
	lo, hi := scale(dpi, 4), scale(dpi, 68)
	return rect{lo, lo, hi, hi}
}

type guideFrame struct {
	level, progress float64
	fault, hover    bool
}

func (c *canvas) drawGuide(frame guideFrame) {
	r := guideRect(c.dpi)
	side := int(r.R - r.L)
	if c.guide == nil {
		c.guide = make([]guidePixel, side*side)
		const ss = 4
		for i := range c.guide {
			var off, on [3]uint32
			for sy := range ss {
				for sx := range ss {
					x := (float64((i%side)*ss+sx)+.5)*64/float64(side*ss) - 32
					y := (float64((i/side)*ss+sy)+.5)*64/float64(side*ss) - 32
					p := guideSample(x, y)
					for j := range 3 {
						off[j] += p.off >> (j * 8) & 255
						on[j] += p.on >> (j * 8) & 255
					}
				}
			}
			for j := range 3 {
				c.guide[i].off |= (off[j] / (ss * ss)) << (j * 8)
				c.guide[i].on |= (on[j] / (ss * ss)) << (j * 8)
			}
		}
	}
	for y := range side {
		row := (int(r.T)+y)*c.width + int(r.L)
		for x, p := range c.guide[y*side : (y+1)*side] {
			pixel := blendGuide(p.off, p.on, frame.level)
			if frame.fault && p.on != p.off {
				// Keep the black inlay. Tint the lit plastic and its bloom.
				light := max(0, int(p.on>>16)-int(base>>16))
				red := min(255, light*3/2+int(base>>16))
				tint := uint32(red)<<16 | uint32(27+light/5)<<8 | uint32(30+light/7)
				pixel = blendGuide(p.off, tint, frame.level)
			}
			c.pixels[row+x] = pixel
		}
	}
	if frame.hover || frame.progress > 0 {
		c.guideRing(frame.progress)
	}
}

// The arc starts at twelve o'clock and grows clockwise. A thin track is
// visible on hover. During a hold it becomes a green confirmation ring.
func (c *canvas) guideRing(progress float64) {
	ink := uint32(0x8c9b97)
	if progress > 0 {
		ink = 0x48534f
	}
	for i := 0; i < 240; i++ {
		a := 2 * math.Pi * float64(i) / 240
		c.dot(guideX+24*math.Sin(a), guideY-24*math.Cos(a), .65, ink)
	}
	for i := 0; i < int(progress*240); i++ {
		a := 2 * math.Pi * float64(i) / 240
		c.dot(guideX+24*math.Sin(a), guideY-24*math.Cos(a), 1.75, accent)
	}
}
