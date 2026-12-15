package tray

import (
	"strings"
	"unsafe"

	"xboxpipe/internal/audio"
	"xboxpipe/internal/config"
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

var sensitivities = []struct {
	label string
	value float64
}{
	{"低 (0.6x)", .6}, {"标准 (1.0x)", 1}, {"较快 (1.5x)", 1.5}, {"高 (2.0x)", 2},
}

const (
	sensitivityBase = 50
	kbmModeBase     = 60
)

var kbmModes = []struct {
	label string
	value string
}{
	{"原生键鼠 (推荐 · 使命召唤等)", config.KBMModeNative},
	{"虚拟手柄 (通用游戏)", config.KBMModeGamepad},
}

func (w *window) inputMenu(menu uintptr) {
	s := w.ctrl.State()
	label := "开启键鼠控制"
	if s.KBMEnabled {
		label = "关闭键鼠控制"
	}
	addItem(menu, 0, uintptr(keyboardMouse), label+" ("+s.KBMHotkey+")")
	addItem(menu, 0, uintptr(recordHotkey), "设置键鼠切换快捷键…")
	hudFlags := uintptr(0)
	if s.KBMHUD {
		hudFlags = mfChecked
	}
	addItem(menu, hudFlags, uintptr(toggleHUD), "接管时显示快捷键浮窗")
	if modeSub, _, _ := createMenu.Call(); modeSub != 0 {
		for i, item := range kbmModes {
			flags := uintptr(0)
			if s.KBMMode == item.value {
				flags = mfChecked
			}
			addItem(modeSub, flags, uintptr(kbmModeBase+i), item.label)
		}
		if !addItem(menu, mfPopup, modeSub, "键鼠模式") {
			destroyMenu.Call(modeSub)
		}
	}
	sub, _, _ := createMenu.Call()
	if sub == 0 {
		return
	}
	for i, item := range sensitivities {
		flags := uintptr(0)
		if s.MouseSensitivity == item.value {
			flags = mfChecked
		}
		addItem(sub, flags, uintptr(sensitivityBase+i), item.label)
	}
	if !addItem(menu, mfPopup, sub, "鼠标灵敏度") {
		destroyMenu.Call(sub)
	}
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
	w.inputMenu(menu)
	addItem(menu, mfSeparator, 0, "")
	w.submenu(menu, items, false)
	w.submenu(menu, items, true)
	addItem(menu, mfSeparator, 0, "")
	addItem(menu, 0, uintptr(reconnect), "重新连接主机")
	addItem(menu, 0, uintptr(openLog), "打开诊断日志")
	addItem(menu, 0, uintptr(quit), "退出")
	pos := cursor()
	setForeground.Call(w.hwnd)
	// TPM_RETURNCMD | TPM_RIGHTBUTTON
	id, _, _ := trackMenu.Call(menu, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, w.hwnd, 0)
	postMessage.Call(w.hwnd, 0, 0, 0)
	if id >= sensitivityBase && id < sensitivityBase+uintptr(len(sensitivities)) {
		w.ctrl.SetMouseSensitivity(sensitivities[id-sensitivityBase].value)
		return
	}
	if id >= kbmModeBase && id < kbmModeBase+uintptr(len(kbmModes)) {
		w.ctrl.SetKBMMode(kbmModes[id-kbmModeBase].value)
		return
	}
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
