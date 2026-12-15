package tray

import (
	"math"
	"unsafe"
)

const (
	cardWidth   = 368
	cardHeight  = 318
	footerY     = 270
	sliderLeft  = 70
	sliderRight = 282
)

type action int

const (
	nothing action = iota
	header
	mute
	slider
	microphone
	keyboardMouse
	recordHotkey
	toggleHUD
	devices
	reconnect
	quit
	show
	openLog
)

func hit(x, y int) action {
	switch {
	case y >= 0 && y < 72 && x >= 0 && x < cardWidth:
		return header
	case y >= 84 && y < 130:
		if x >= 14 && x < 59 {
			return mute
		}
		if x >= 60 && x < 352 {
			return slider
		}
	case y >= 138 && y < 193 && x >= 16 && x < 352:
		return microphone
	case y >= 201 && y < 256 && x >= 16 && x < 352:
		if x >= 224 && x < 283 && y < 233 {
			return recordHotkey
		}
		return keyboardMouse
	case y >= footerY && y < footerY+36:
		if x >= 16 && x < 216 {
			return devices
		}
		if x >= 220 && x < 292 {
			return reconnect
		}
		if x >= 296 && x < 352 {
			return quit
		}
	}
	return nothing
}
func gainAt(x int) float64 {
	pct := math.Round(200 * float64(x-sliderLeft) / (sliderRight - sliderLeft))
	if math.Abs(pct-100) <= 3 {
		pct = 100
	}
	return max(0, min(2, pct/100))
}
func scale(dpi, v int32) int32 { return (dpi*v + 48) / 96 }

// Use the work area's edge nearest the icon, including left/top taskbars
// and monitors whose desktop coordinates are negative.
func place(p point, work rect, dpi int32) rect {
	gap := scale(dpi, 10)
	w, h := scale(dpi, cardWidth), scale(dpi, cardHeight)
	x, y := p.X-w/2, p.Y-h-gap
	switch {
	case p.Y >= work.B:
		y = work.B - h - gap
	case p.Y <= work.T:
		y = work.T + gap
	case p.X >= work.R:
		x, y = work.R-w-gap, p.Y-h/2
	case p.X <= work.L:
		x, y = work.L+gap, p.Y-h/2
	case y < work.T:
		y = p.Y + gap
	}
	x = max(work.L+gap, min(x, work.R-w-gap))
	y = max(work.T+gap, min(y, work.B-h-gap))
	return rect{x, y, x + w, y + h}
}

func cursor() point {
	var p point
	cursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p
}
func (w *window) anchor() point {
	id := identifier{Window: w.hwnd, ID: 1}
	id.Size = uint32(unsafe.Sizeof(id))
	var r rect
	if hr, _, _ := iconRect.Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&r))); hr == 0 && r.R > r.L && r.B > r.T {
		return point{(r.L + r.R) / 2, (r.T + r.B) / 2}
	}
	return cursor()
}

func (w *window) position() {
	p := w.anchor()
	packed := uintptr(uint64(uint32(p.X)) | uint64(uint32(p.Y))<<32)
	m, _, _ := monitorFromPoint.Call(packed, 2)
	var info monitorInfo
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfo.Call(m, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return
	}
	var x, y int32
	w.dpi = 96
	if monitorDPI.Find() == nil {
		if hr, _, _ := monitorDPI.Call(m, 0, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); hr == 0 && x > 0 {
			w.dpi = x
		}
	}
	if w.dpi == 96 && windowDPI.Find() == nil && w.hwnd != 0 {
		if d, _, _ := windowDPI.Call(w.hwnd); d > 0 {
			w.dpi = int32(d)
		}
	}
	r := place(p, info.Work, w.dpi)
	setWindowPos.Call(w.hwnd, ^uintptr(0), uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), 0x10)
}
