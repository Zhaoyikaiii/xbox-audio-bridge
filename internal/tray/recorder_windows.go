package tray

import (
	"strings"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/kbm"
)

type recorder struct {
	active, rightCtrl bool
	target            kbm.ControlAction
	mods              uint32
	problem           string
}

func shortcutText(s bridge.State, a kbm.ControlAction) string {
	if s.Hotkeys[a].VK == 0 {
		return "未设置"
	}
	key := s.Hotkeys[a].String()
	if s.HotkeyUnavailable[a] {
		return key + " (不可用)"
	}
	return key
}

func compactKey(s bridge.State, a kbm.ControlAction) string {
	text := shortcutText(s, a)
	text = strings.ReplaceAll(text, "+Up", "+↑")
	return strings.ReplaceAll(text, "+Down", "+↓")
}

func (r recorder) prompt() (string, uint32) {
	if r.problem != "" {
		return r.problem, warn
	}
	return "请按下新快捷键 · Esc 取消", accent
}

func (w *window) recordHotkey(target kbm.ControlAction) {
	on := target != kbm.ControlNone
	if err := w.ctrl.RecordHotkey(on); err != nil {
		w.alert(err.Error())
		on = false
	}
	w.record = recorder{active: on, target: target}
	invalidate.Call(w.hwnd, 0, 0)
}

func (w *window) recordKey(id, wp, lp uintptr) {
	r := &w.record
	down := id == wmKey || id == wmSysKey
	if down && lp&(1<<30) != 0 {
		return
	} // repeat
	vk := uint32(wp)
	if down && vk == 27 && r.mods == 0 {
		w.recordHotkey(kbm.ControlNone)
		return
	}
	if vk == 17 && lp&(1<<24) != 0 {
		vk = kbm.RightCtrl
	}
	if mod := kbm.Modifier(vk); mod != 0 {
		if down {
			r.rightCtrl = vk == kbm.RightCtrl && r.mods == 0
			r.mods |= mod
			return
		}
		r.mods &^= mod
		if vk != kbm.RightCtrl || !r.rightCtrl {
			return
		}
	} else if !down {
		return
	}
	r.rightCtrl = false
	h := kbm.Hotkey{Modifiers: r.mods, VK: vk}
	if err := w.ctrl.SetHotkey(r.target, h.String()); err != nil {
		r.problem = err.Error()
	} else {
		*r = recorder{}
	}
	invalidate.Call(w.hwnd, 0, 0)
}
