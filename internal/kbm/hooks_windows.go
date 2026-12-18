package kbm

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	keyboardProc = windows.NewCallback(keyboardHook)
	mouseProc    = windows.NewCallback(mouseHook)
	nextHook     = user.NewProc("CallNextHookEx")
	asyncKey     = user.NewProc("GetAsyncKeyState")
)

// Only accessed on the thread that owns the low-level hooks. Windows calls
// them before updating its key state, so track both sides of each modifier.
type inputState struct {
	mapper        Mapper
	native        NativeTracker
	useNative     bool
	hotkeys       Hotkeys
	mapping       KeyMap
	localHeld     [256]bool
	mappedHeld    [256]uint8
	inherited     [256]bool
	ctrlSwallowed [256]ControlAction
	exiting       bool
	drain         uint32
}

func (s *inputState) modifiers() uint32 {
	var bits uint32
	for _, v := range [...]uint32{LeftShift, 0xa1, LeftCtrl, RightCtrl, 0xa4, 0xa5, 0x5b, 0x5c} {
		if s.localHeld[v] || s.inherited[v] {
			bits |= Modifier(v)
		}
	}
	return bits
}

// An activation chord (or mouse click) may still be down at handoff.
// Let Windows see the corresponding releases, but never map repeats.
func (s *inputState) inherit() {
	for v := 1; v < len(s.inherited); v++ {
		state, _, _ := syscall.SyscallN(asyncKey.Addr(), uintptr(v))
		s.inherited[v] = state&0x8000 != 0
	}
}

func (s *inputState) keyEvent(v uint32, down bool) (swallow bool, ev Event, hasEvent bool) {
	if s.exiting {
		if v != s.drain || v == 0 {
			return false, Event{}, false
		}
		if !down {
			s.drain = 0
		}
		return true, Event{}, false
	}
	if v >= 256 {
		return true, Event{}, false
	}
	// Always pass laptop hardware volume keys (Mute/Down/Up) straight to Windows.
	if v == 0xad || v == 0xae || v == 0xaf {
		return false, Event{}, false
	}
	if s.inherited[v] {
		if !down {
			s.inherited[v] = false
		}
		return down || v == s.hotkeys[ControlToggle].VK, Event{}, false
	}
	if held := s.ctrlSwallowed[v]; held != ControlNone {
		// A modifier release during auto-repeat must not turn the same
		// physical key press into another action or a game input.
		if !down {
			s.ctrlSwallowed[v] = ControlNone
		} else if held.Repeats() && s.hotkeys[held].Modifiers == s.modifiers() {
			return true, Event{Kind: EventControl, Control: held}, true
		}
		return true, Event{}, false
	}
	if down && !s.localHeld[v] {
		mods := s.modifiers()
		if v == 27 && mods&(Ctrl|Shift) == Ctrl|Shift || v == 46 && mods&(Ctrl|Alt) == Ctrl|Alt {
			s.exiting = true
			return false, Event{}, false
		}
		// Match exact audio bindings before the toggle's extra-modifier
		// fallback, e.g. Ctrl+Alt+V for mic with Ctrl+V for capture.
		for a := ControlVolUp; a < ControlCount; a++ {
			if h := s.hotkeys[a]; h.VK != 0 && h.VK == v && h.Modifiers == mods {
				s.ctrlSwallowed[v] = a
				return true, Event{Kind: EventControl, Control: a}, true
			}
		}
		if h := s.hotkeys[ControlToggle]; h.VK == v && mods&h.Modifiers == h.Modifiers {
			s.exiting = true
			s.drain = v
			return true, Event{}, false
		}
	}
	// Keep local shortcuts on Windows VKs. Multiple keys may map to the same
	// Xbox key, so release it only when the last source has been released.
	if s.localHeld[v] == down {
		return true, Event{}, false
	}
	s.localHeld[v] = down
	if target := s.mapping[v]; target != 0 {
		v = uint32(target)
	}
	if down {
		s.mappedHeld[v]++
		if s.mappedHeld[v] > 1 {
			return true, Event{}, false
		}
	} else {
		s.mappedHeld[v]--
		if s.mappedHeld[v] != 0 {
			return true, Event{}, false
		}
	}
	s.mapper.Key(v, down)
	if s.useNative {
		if mouseButtonBit(v) != 0 {
			if st, ok := s.native.MouseButton(v, down); ok {
				return true, Event{Kind: EventMouse, Mouse: st}, true
			}
		} else if ke, ok := s.native.Key(v, down); ok {
			return true, Event{Kind: EventKey, Key: ke}, true
		}
	}
	return true, Event{}, false
}

func (s *inputState) key(v uint32, down bool) bool {
	swallow, _, _ := s.keyEvent(v, down)
	return swallow
}

func keyboardHook(code, wp uintptr, event *struct {
	VK, Scan, Flags, Time uint32
	Extra                 uintptr
}) uintptr {
	if c := owner.Load(); int32(code) == 0 && c != nil && c.keyboard != 0 && (!c.bypass.Load() || c.input.drain != 0) {
		was, drain := c.input.exiting, c.input.drain
		swallow, ev, hasEv := c.input.keyEvent(event.VK, wp == 0x100 || wp == 0x104)
		if hasEv {
			c.emit(ev)
		}
		if was != c.input.exiting || drain != c.input.drain {
			syscall.SyscallN(postMessage.Addr(), c.hwnd, wmRelease, 0, 0)
		}
		if swallow {
			return 1
		}
	}
	r, _, _ := syscall.SyscallN(nextHook.Addr(), 0, code, wp, uintptr(unsafe.Pointer(event)))
	return r
}

func mouseButton(msg uintptr, data uint32) (uint32, bool) {
	switch msg {
	case 0x201, 0x202:
		return MouseLeft, msg == 0x201
	case 0x204, 0x205:
		return MouseRight, msg == 0x204
	case 0x207, 0x208:
		return MouseMiddle, msg == 0x207
	case 0x20b, 0x20c:
		if data>>16 == 2 {
			return MouseX2, msg == 0x20b
		}
		return MouseX1, msg == 0x20b
	}
	return 0, false
}

func mouseHook(code, wp uintptr, event *struct {
	X, Y              int32
	Data, Flags, Time uint32
	Extra             uintptr
}) uintptr {
	if c := owner.Load(); int32(code) == 0 && c != nil && c.mouse != 0 && !c.bypass.Load() && !c.input.exiting {
		if c.input.useNative {
			switch wp {
			case 0x020a: // WM_MOUSEWHEEL
				c.input.native.Wheel(0, int32(int16(event.Data>>16)))
				return 1
			case 0x020e: // WM_MOUSEHWHEEL
				c.input.native.Wheel(int32(int16(event.Data>>16)), 0)
				return 1
			}
		}
		v, down := mouseButton(wp, event.Data)
		// Movement and both wheel directions are swallowed, never integrated
		// from screen coordinates. WM_INPUT supplies unclipped relative motion.
		if v == 0 {
			return 1
		}
		swallow, ev, hasEv := c.input.keyEvent(v, down)
		if hasEv {
			c.emit(ev)
		}
		if swallow {
			return 1
		}
	}
	r, _, _ := syscall.SyscallN(nextHook.Addr(), 0, code, wp, uintptr(unsafe.Pointer(event)))
	return r
}
