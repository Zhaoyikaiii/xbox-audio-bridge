package tray

import (
	"strings"
	"unsafe"

	"xbox-audio-bridge/internal/audio"
)

const (
	mfChecked   = 8
	mfPopup     = 16
	mfSeparator = 0x800
	mfDisabled  = 3
)

func addItem(menu, flags, id uintptr, label string) bool {
	ptr := wide(strings.ReplaceAll(label, "&", "&&"))
	ok, _, _ := appendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(ptr)))
	return ok != 0
}

type choice struct {
	input bool
	id    string
}

func (w *window) submenu(menu uintptr, items map[uintptr]choice, input bool) {
	sub, _, _ := createMenu.Call()
	if sub == 0 {
		return
	}
	label, selected, list := "输出设备", w.ctrl.OutputDevice(), audio.Devices
	if input {
		label, selected, list = "麦克风设备", w.ctrl.MicDevice(), audio.InputDevices
	}
	ds, err := list()
	current, _ := audio.Select(ds, selected)
	add := func(id, name string, checked bool) {
		key := uintptr(100 + len(items))
		items[key] = choice{input, id}
		flags := uintptr(0)
		if checked {
			flags = mfChecked
		}
		addItem(sub, flags, key, name)
	}
	add("", "Windows 默认设备", selected == "")
	addItem(sub, mfSeparator, 0, "")
	if err != nil || len(ds) == 0 {
		addItem(sub, mfDisabled, 0, "没有可用设备")
	}
	for _, d := range ds {
		label := d.Name
		if d.Default {
			label += "  (默认)"
		}
		add(d.ID, label, selected != "" && current.ID == d.ID)
	}
	if !addItem(menu, mfPopup, sub, label) {
		destroyMenu.Call(sub)
	}
}

func (w *window) menu() {
	if w.menuOpen || w.closing {
		return
	}
	menu, _, _ := createMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu) // also destroys attached submenus
	w.menuOpen = true
	defer func() { w.menuOpen = false }()
	items := make(map[uintptr]choice)
	muteText, micText := "静音", "打开麦克风"
	if w.ctrl.Muted() {
		muteText = "取消静音"
	}
	if w.ctrl.MicEnabled() {
		micText = "关闭麦克风"
	}
	addItem(menu, 0, uintptr(show), "打开控制面板")
	addItem(menu, mfSeparator, 0, "")
	addItem(menu, 0, uintptr(mute), muteText)
	addItem(menu, 0, uintptr(microphone), micText)
	w.submenu(menu, items, false)
	w.submenu(menu, items, true)
	addItem(menu, mfSeparator, 0, "")
	addItem(menu, 0, uintptr(reconnect), "重新连接主机")
	addItem(menu, 0, uintptr(quit), "退出")
	pos := cursor()
	setForeground.Call(w.hwnd)
	// TPM_RETURNCMD | TPM_RIGHTBUTTON
	id, _, _ := trackMenu.Call(menu, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, w.hwnd, 0)
	postMessage.Call(w.hwnd, 0, 0, 0)
	if item, ok := items[id]; ok {
		var err error
		if item.input {
			err = w.ctrl.SetMicDevice(item.id)
		} else {
			err = w.ctrl.SetOutputDevice(item.id)
		}
		if err != nil {
			w.notify(nimModify, nifInfo, 0, "", err.Error())
		}
		return
	}
	w.act(action(id))
}
