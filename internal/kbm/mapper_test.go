package kbm

import (
	"math"
	"testing"

	"xbox-audio-bridge/internal/rtc"
)

func TestHotkeys(t *testing.T) {
	for input, want := range map[string]string{"Ctrl+Alt+X": "Ctrl+Alt+X", " alt + ctrl + x ": "Ctrl+Alt+X", "Alt+Z": "Alt+Z", "F8": "F8", "ScrollLock": "ScrollLock", "Pause": "Pause", "RightCtrl": "RightCtrl", "Shift+F24": "Shift+F24", "Win+Numpad0": "Win+Numpad0", "Ctrl+~": "Ctrl+Backquote", "Ctrl+Del": "Ctrl+Delete", "Alt+9": "Alt+9"} {
		h, err := ParseHotkey(input)
		if err != nil || h.String() != want {
			t.Fatal(input, h, err)
		}
		if again, err := ParseHotkey(h.String()); err != nil || again != h {
			t.Fatal(h, err)
		}
	}
	if h, _ := ParseHotkey("Ctrl+Alt+X"); h != (Hotkey{3, 'X'}) {
		t.Fatal(h)
	}
	for _, bad := range []string{"", "A", "1", "Enter", "Space", "Esc", "Ctrl+Alt+Del", "Ctrl+Shift+Esc", "Alt+F4", "Ctrl+Ctrl+X", "Ctrl", "Ctrl+", "Ctrl++A", "Alt+Tab", "F25", "Win+L", "Numpad0", "Shift+RightCtrl"} {
		if h, err := ParseHotkey(bad); err == nil {
			t.Fatal(bad, h)
		}
	}
}

func TestMapperButtons(t *testing.T) {
	m := NewMapper(1)
	for mask, keys := range map[uint16][]uint32{
		rtc.A: {13, 32}, rtc.B: {8, LeftCtrl, 'C'}, rtc.X: {'R', 'F'}, rtc.Y: {'T', 'Y', '1'},
		rtc.LeftShoulder: {'Q', MouseX1}, rtc.RightShoulder: {'E', MouseX2},
		rtc.LeftThumb: {LeftShift}, rtc.RightThumb: {MouseMiddle, 'G'}, rtc.Menu: {27}, rtc.View: {9}, rtc.Nexus: {36, 123},
		rtc.DPadUp: {38}, rtc.DPadDown: {40}, rtc.DPadLeft: {37}, rtc.DPadRight: {39},
	} {
		for _, key := range keys {
			if !m.Key(key, true) || m.Key(key, true) || m.Step().Buttons != mask {
				t.Fatal(key, mask)
			}
			m.Key(key, false)
		}
		for _, key := range keys {
			m.Key(key, true)
		}
		for _, key := range keys {
			if m.Step().Buttons != mask {
				t.Fatal("alias released too soon", key)
			}
			m.Key(key, false)
		}
		if m.Step() != (rtc.GamepadState{}) {
			t.Fatal("button stuck", mask)
		}
	}
}

func TestMapperAxesAndReset(t *testing.T) {
	m := NewMapper(1)
	m.Key('W', true)
	if m.Step().LeftThumbY != 32767 {
		t.Fatal("up")
	}
	m.Key('D', true)
	s := m.Step()
	if s.LeftThumbX != 23170 || s.LeftThumbY != 23170 {
		t.Fatal("diagonal", s)
	}
	m.Key('S', true)
	if m.Step().LeftThumbY != 0 {
		t.Fatal("opposites")
	}
	m.Key(MouseLeft, true)
	m.Key(MouseRight, true)
	m.Key('G', true)
	m.Move(0, 1000)
	s = m.Step()
	if s.LeftTrigger != 65535 || s.RightTrigger != 65535 || s.RightThumbY != -32767 {
		t.Fatal(s)
	}
	m.Move(5, -5)
	if m.Reset() != (rtc.GamepadState{}) || m.Step() != (rtc.GamepadState{}) {
		t.Fatal("stuck state")
	}
	m.Move(400, -400)
	s = m.Step()
	if math.Abs(math.Hypot(float64(s.RightThumbX), float64(s.RightThumbY))-32767) > 1 || s.RightThumbY <= 0 {
		t.Fatal("radial clamp", s)
	}
	if tail := m.Step(); tail.RightThumbX <= 0 || tail.RightThumbX >= s.RightThumbX || m.Step() != (rtc.GamepadState{}) {
		t.Fatal("decay", tail)
	}
	var prev int16
	for _, v := range []float64{.2, 1, 3} {
		m := NewMapper(v)
		m.Move(1, 0)
		if x := m.Step().RightThumbX; x <= prev {
			t.Fatal("dead zone or sensitivity", x)
		} else {
			prev = x
		}
	}
}
