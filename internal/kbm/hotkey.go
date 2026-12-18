// Package kbm maps local input to a single xHome gamepad.
package kbm

import (
	"errors"
	"fmt"
	"strings"

	"xboxpipe/internal/config"
)

// Values match the Win32 MOD_* and VK_* constants.
const (
	Alt uint32 = 1 << iota
	Ctrl
	Shift
	Win
)
const (
	LeftCtrl    = 0xa2
	RightCtrl   = 0xa3
	LeftShift   = 0xa0
	MouseLeft   = 1
	MouseRight  = 2
	MouseMiddle = 4
	MouseX1     = 5
	MouseX2     = 6
)

type Hotkey struct{ Modifiers, VK uint32 }

// Hotkeys is a value snapshot shared by the recorder, input thread and HUD.
type Hotkeys [ControlCount]Hotkey

func (a ControlAction) Repeats() bool { return a == ControlVolUp || a == ControlVolDown }

func (a ControlAction) Label() string {
	return [...]string{"", "切换键鼠", "增大音量", "减小音量", "静音", "开关麦克风"}[a]
}

func (keys Hotkeys) Check(a ControlAction, h Hotkey) error {
	if a <= ControlNone || a >= ControlCount || h.VK == 0 {
		return errors.New("快捷键无效")
	}
	if h.VK == RightCtrl && a != ControlToggle {
		return errors.New("单按右 Ctrl 仅支持切换键鼠")
	}
	for other := ControlToggle; other < ControlCount; other++ {
		if other != a && keys[other] == h {
			return fmt.Errorf("%s 已用于%s", h, other.Label())
		}
	}
	return nil
}

// Older settings have only ToggleHotkey. Preserve it even if it occupies
// one of the new default audio shortcuts.
func LoadHotkeys(s config.Settings) (Hotkeys, error) {
	var keys Hotkeys
	var problems error
	defaults := [ControlCount]string{ControlToggle: config.DefaultHotkey, ControlVolUp: "Ctrl+Alt+Up",
		ControlVolDown: "Ctrl+Alt+Down", ControlMute: "Ctrl+Alt+M", ControlMic: "Ctrl+Alt+V"}
	saved := [ControlCount]string{ControlToggle: s.ToggleHotkey, ControlVolUp: s.VolumeUpHotkey,
		ControlVolDown: s.VolumeDownHotkey, ControlMute: s.MuteHotkey, ControlMic: s.MicHotkey}
	for a := ControlToggle; a < ControlCount; a++ {
		spec := saved[a]
		if spec == "" {
			spec = defaults[a]
		}
		h, err := ParseHotkey(spec)
		if err == nil {
			err = keys.Check(a, h)
		}
		if err != nil {
			problems = errors.Join(problems, fmt.Errorf("%s：%w", a.Label(), err))
			if a != ControlToggle {
				continue
			}
			h, _ = ParseHotkey(config.DefaultHotkey)
		}
		keys[a] = h
	}
	return keys, problems
}

var modifiers = []struct {
	name string
	bit  uint32
}{
	{"Ctrl", Ctrl}, {"Alt", Alt}, {"Shift", Shift}, {"Win", Win},
}

var keyNames = map[uint32]string{
	8: "Backspace", 9: "Tab", 13: "Enter", 19: "Pause", 20: "CapsLock", 27: "Esc", 32: "Space",
	33: "PageUp", 34: "PageDown", 35: "End", 36: "Home", 37: "Left", 38: "Up", 39: "Right", 40: "Down",
	44: "PrintScreen", 45: "Insert", 46: "Delete", 144: "NumLock", 145: "ScrollLock", RightCtrl: "RightCtrl",
	106: "Multiply", 107: "Add", 109: "Subtract", 110: "Decimal", 111: "Divide",
	186: "Semicolon", 187: "Equals", 188: "Comma", 189: "Minus", 190: "Period", 191: "Slash", 192: "Backquote",
	219: "LeftBracket", 220: "Backslash", 221: "RightBracket", 222: "Quote",
}

func init() {
	for i := uint32(0); i < 26; i++ {
		keyNames['A'+i] = string(rune('A' + i))
	}
	for i := uint32(0); i < 10; i++ {
		keyNames['0'+i] = string(rune('0' + i))
		keyNames[96+i] = fmt.Sprintf("Numpad%d", i)
	}
	for i := uint32(0); i < 24; i++ {
		keyNames[112+i] = fmt.Sprintf("F%d", i+1)
	}
}

func (h Hotkey) String() string {
	var parts []string
	for _, m := range modifiers {
		if h.Modifiers&m.bit != 0 {
			parts = append(parts, m.name)
		}
	}
	return strings.Join(append(parts, keyNames[h.VK]), "+")
}

func ParseHotkey(s string) (Hotkey, error) {
	var h Hotkey
	parts := strings.Split(s, "+")
	invalid := errors.New("快捷键无效，请使用组合键或 F8 等功能键")
	for _, part := range parts[:len(parts)-1] {
		var bit uint32
		for _, m := range modifiers {
			if strings.EqualFold(m.name, strings.TrimSpace(part)) {
				bit = m.bit
			}
		}
		if bit == 0 || h.Modifiers&bit != 0 {
			return Hotkey{}, invalid
		}
		h.Modifiers |= bit
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	switch strings.ToLower(key) {
	case "del":
		key = "Delete"
	case "esc", "escape":
		key = "Esc"
	case "~", "\x60":
		key = "Backquote"
	case "pgup":
		key = "PageUp"
	case "pgdn":
		key = "PageDown"
	}
	for code, name := range keyNames {
		if strings.EqualFold(name, key) {
			h.VK = code
			break
		}
	}
	v, m := h.VK, h.Modifiers
	if v == 0 || v == RightCtrl && m != 0 {
		return Hotkey{}, invalid
	}
	if m == 0 && !(v >= 112 && v <= 135 || v == 19 || v == 20 || v == 144 || v == 145 || v == RightCtrl) {
		return Hotkey{}, invalid
	}
	if v == 46 && m&(Ctrl|Alt) == Ctrl|Alt || v == 27 && m&Ctrl != 0 ||
		m&Alt != 0 && (v == 115 || v == 9 || v == 27) || m&Win != 0 && v == 'L' {
		return Hotkey{}, errors.New("此组合键由系统保留，请换一个快捷键")
	}
	return h, nil
}

func Modifier(v uint32) uint32 {
	switch v {
	case 16, LeftShift, 0xa1:
		return Shift
	case 17, LeftCtrl, RightCtrl:
		return Ctrl
	case 18, 0xa4, 0xa5:
		return Alt
	case 0x5b, 0x5c:
		return Win
	}
	return 0
}
