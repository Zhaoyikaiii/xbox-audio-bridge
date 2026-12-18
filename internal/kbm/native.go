package kbm

import (
	"math"

	"xboxpipe/internal/config"
	"xboxpipe/internal/rtc"
)

type EventKind uint8

const (
	EventGamepad EventKind = iota + 1
	EventMouse
	EventKey
	EventControl
)

type ControlAction uint8

const (
	ControlNone ControlAction = iota
	ControlToggle
	ControlVolUp
	ControlVolDown
	ControlMute
	ControlMic
	ControlCount
)

type Event struct {
	Kind    EventKind
	Gamepad rtc.GamepadState
	Mouse   rtc.MouseState
	Key     rtc.KeyEvent
	Control ControlAction
}

// NormalizeNativeVK maps Windows left/right modifier VKs to browser-style generic VKs
// matching Greenlight's KeyboardEvent.keyCode values.
func NormalizeNativeVK(vk uint32) uint8 {
	switch vk {
	case 0xa0, 0xa1: // VK_LSHIFT, VK_RSHIFT
		return 0x10
	case 0xa2, 0xa3: // VK_LCONTROL, VK_RCONTROL
		return 0x11
	case 0xa4, 0xa5: // VK_LMENU, VK_RMENU
		return 0x12
	}
	if vk == 0 || vk >= 256 {
		return 0
	}
	return uint8(vk)
}

func mouseButtonBit(vk uint32) uint8 {
	switch vk {
	case MouseLeft:
		return rtc.MouseButtonLeft
	case MouseRight:
		return rtc.MouseButtonRight
	case MouseMiddle:
		return rtc.MouseButtonMiddle
	case MouseX1:
		return rtc.MouseButtonX1
	case MouseX2:
		return rtc.MouseButtonX2
	default:
		return 0
	}
}

// NativeTracker converts Windows hook/raw input into Greenlight-compatible native
// ReportTypes.Mouse (32) and ReportTypes.Keyboard (64) events without allocations.
type NativeTracker struct {
	sensitivity float64
	rawHeld     [256]bool
	normHeld    [256]bool
	buttons     uint8
	dx, dy      int32
	wx, wy      int32
}

func NewNativeTracker(sensitivity float64) *NativeTracker {
	return &NativeTracker{sensitivity: config.ClampSensitivity(sensitivity)}
}

func (n *NativeTracker) SetSensitivity(v float64) {
	n.sensitivity = config.ClampSensitivity(v)
}

func (n *NativeTracker) Move(dx, dy int32) {
	n.dx += dx
	n.dy += dy
}

func (n *NativeTracker) Wheel(wx, wy int32) {
	n.wx += wx
	n.wy += wy
}

func (n *NativeTracker) Key(vk uint32, down bool) (rtc.KeyEvent, bool) {
	if vk == 0 || vk >= 256 || mouseButtonBit(vk) != 0 {
		return rtc.KeyEvent{}, false
	}
	n.rawHeld[vk] = down
	norm := NormalizeNativeVK(vk)
	if norm == 0 {
		return rtc.KeyEvent{}, false
	}
	pressed := down
	if !down {
		// Keep generic modifier pressed if its opposite side is still held.
		switch norm {
		case 0x10:
			pressed = n.rawHeld[0xa0] || n.rawHeld[0xa1] || n.rawHeld[0x10]
		case 0x11:
			pressed = n.rawHeld[0xa2] || n.rawHeld[0xa3] || n.rawHeld[0x11]
		case 0x12:
			pressed = n.rawHeld[0xa4] || n.rawHeld[0xa5] || n.rawHeld[0x12]
		}
	}
	if n.normHeld[norm] == pressed {
		return rtc.KeyEvent{}, false
	}
	n.normHeld[norm] = pressed
	return rtc.KeyEvent{Pressed: pressed, KeyCode: norm}, true
}

func (n *NativeTracker) MouseButton(vk uint32, down bool) (rtc.MouseState, bool) {
	bit := mouseButtonBit(vk)
	if bit == 0 {
		return rtc.MouseState{}, false
	}
	prev := n.buttons
	if down {
		n.buttons |= bit
	} else {
		n.buttons &^= bit
	}
	if n.buttons == prev {
		return rtc.MouseState{}, false
	}
	return n.takeMouse(), true
}

func (n *NativeTracker) FlushMouse() (rtc.MouseState, bool) {
	if n.dx == 0 && n.dy == 0 && n.wx == 0 && n.wy == 0 {
		return rtc.MouseState{}, false
	}
	return n.takeMouse(), true
}

func (n *NativeTracker) takeMouse() rtc.MouseState {
	// Greenlight multiplies pointer movementX/Y by 2; scale smoothly by sensitivity.
	sx := scaleDelta(n.dx, n.sensitivity*2)
	sy := scaleDelta(n.dy, n.sensitivity*2)
	st := rtc.MouseState{
		X:        sx,
		Y:        sy,
		WheelX:   n.wx,
		WheelY:   n.wy,
		Buttons:  n.buttons,
		Relative: 0,
	}
	n.dx, n.dy, n.wx, n.wy = 0, 0, 0, 0
	return st
}

func scaleDelta(d int32, factor float64) int32 {
	if d == 0 {
		return 0
	}
	v := int32(math.Round(float64(d) * factor))
	if v == 0 {
		if d > 0 {
			return 1
		}
		return -1
	}
	return v
}

func (n *NativeTracker) ReleaseAll(emit func(Event)) {
	for vk := 1; vk < len(n.normHeld); vk++ {
		if n.normHeld[vk] {
			n.normHeld[vk] = false
			if emit != nil {
				emit(Event{Kind: EventKey, Key: rtc.KeyEvent{Pressed: false, KeyCode: uint8(vk)}})
			}
		}
	}
	clear(n.rawHeld[:])
	if n.buttons != 0 && emit != nil {
		n.buttons = 0
		emit(Event{Kind: EventMouse, Mouse: rtc.MouseState{Buttons: 0, Relative: 0}})
	}
	n.buttons = 0
	n.dx, n.dy, n.wx, n.wy = 0, 0, 0, 0
}
