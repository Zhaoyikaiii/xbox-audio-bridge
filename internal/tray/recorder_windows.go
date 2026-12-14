package tray

import "xbox-audio-bridge/internal/kbm"

type recorder struct {
	active, rightCtrl bool
	mods              uint32
	problem           string
}

func (w *window) recordHotkey(on bool) {
	if err := w.ctrl.RecordHotkey(on); err != nil {
		w.notify(nimModify, nifInfo, 0, "", err.Error())
		on = false
	}
	w.record = recorder{active: on}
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
		w.recordHotkey(false)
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
	if err := w.ctrl.SetKBMHotkey(h.String()); err != nil {
		r.problem = err.Error()
	} else {
		*r = recorder{}
	}
	invalidate.Call(w.hwnd, 0, 0)
}
