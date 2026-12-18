package tray

import (
	"strings"
	"unsafe"

	"xboxpipe/internal/audio"
	"xboxpipe/internal/bridge"
	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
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
	keyMapBase      = 70
)

var keyMaps = []struct{ value, label string }{
	{"auto", "自动（跟随 Windows）"},
	{"windows", "跟随 Windows"},
	{"swap", "交换左 Ctrl 和 Caps Lock"},
	{"ctrl", "两个键都发送 Ctrl"},
}

var kbmModes = []struct {
	label string
	value string
}{
	{"原生键鼠 (推荐 · 使命召唤等)", config.KBMModeNative},
	{"虚拟手柄 (通用游戏)", config.KBMModeGamepad},
}

func keyMapLabel(s bridge.State, i int) string {
	if keyMaps[i].value == "auto" && s.CtrlCapsSwapped {
		return "自动（还原左 Ctrl 和 Caps Lock）"
	}
	return keyMaps[i].label
}

func (w *window) optionItems(menu uintptr, a action) string {
	s := w.ctrl.State()
	item := func(id int, label string, checked bool) {
		var flags uintptr
		if checked {
			flags = mfChecked
		}
		addItem(menu, flags, uintptr(id), label)
	}
	switch a {
	case mappingMenu:
		custom := true
		for i, k := range keyMaps {
			checked := k.value == s.XboxKeyMap
			item(keyMapBase+i, keyMapLabel(s, i), checked)
			custom = custom && !checked
		}
		if custom {
			addItem(menu, mfDisabled|mfChecked, 0, "自定义 · "+s.XboxKeyMap)
		}
		return "Xbox 按键映射"
	case modeMenu:
		for i, k := range kbmModes {
			item(kbmModeBase+i, k.label, s.KBMMode == k.value)
		}
		return "键鼠模式"
	default:
		for i, k := range sensitivities {
			item(sensitivityBase+i, k.label, s.MouseSensitivity == k.value)
		}
		return "鼠标灵敏度"
	}
}

func (w *window) inputMenu(menu uintptr) {
	s := w.ctrl.State()
	label := "开启键鼠控制"
	if s.KBMEnabled {
		label = "关闭键鼠控制"
	}
	addItem(menu, 0, uintptr(keyboardMouse), label+" ("+shortcutText(s, kbm.ControlToggle)+")")
	addItem(menu, 0, uintptr(editShortcuts), "快捷键设置…")
	var flags uintptr
	if s.KBMHUD {
		flags = mfChecked
	}
	addItem(menu, flags, uintptr(toggleHUD), "显示快捷键浮窗 (HUD)")
	for _, a := range []action{mappingMenu, modeMenu, sensitivityMenu} {
		if sub, _, _ := createMenu.Call(); sub != 0 {
			if !addItem(menu, mfPopup, sub, w.optionItems(sub, a)) {
				destroyMenu.Call(sub)
			}
		}
	}
}

func (w *window) submenu(menu uintptr, items map[uintptr]choice, input bool) {
	sub, _, _ := createMenu.Call()
	if sub == 0 {
		return
	}
	label := w.deviceItems(sub, items, input)
	if !addItem(menu, mfPopup, sub, label) {
		destroyMenu.Call(sub)
	}
}

func (w *window) deviceItems(sub uintptr, items map[uintptr]choice, input bool) string {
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
	return label
}

func (w *window) selectDevice(item choice) {
	var err error
	if item.input {
		err = w.ctrl.SetMicDevice(item.id)
	} else {
		err = w.ctrl.SetOutputDevice(item.id)
	}
	if err != nil {
		w.alert(err.Error())
	}
}

func (w *window) outputMenu() {
	if w.menuOpen || w.closing {
		return
	}
	menu, _, _ := createMenu.Call()
	if menu == 0 {
		return
	}
	defer destroyMenu.Call(menu)
	w.menuOpen = true
	defer func() { w.menuOpen = false }()
	items := make(map[uintptr]choice)
	w.deviceItems(menu, items, false)
	pos := cursor()
	setForeground.Call(w.hwnd)
	id, _, _ := trackMenu.Call(menu, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, w.hwnd, 0)
	postMessage.Call(w.hwnd, 0, 0, 0)
	if item, ok := items[id]; ok {
		w.selectDevice(item)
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
	s := w.ctrl.State()
	muteText, micText := "静音", "打开麦克风"
	if s.Muted {
		muteText = "取消静音"
	}
	if s.MicEnabled {
		micText = "关闭麦克风"
	}
	addItem(menu, 0, uintptr(show), "打开控制面板")
	addItem(menu, mfSeparator, 0, "")
	addItem(menu, 0, uintptr(mute), muteText+" ("+shortcutText(s, kbm.ControlMute)+")")
	addItem(menu, 0, uintptr(microphone), micText+" ("+shortcutText(s, kbm.ControlMic)+")")
	w.inputMenu(menu)
	addItem(menu, mfSeparator, 0, "")
	w.submenu(menu, items, false)
	w.submenu(menu, items, true)
	addItem(menu, mfSeparator, 0, "")
	switch {
	case s.Status == bridge.Idle:
		addItem(menu, 0, uintptr(connectConsole), "连接 Xbox（可能唤醒主机）")
	case s.Status == bridge.Suspending || s.Status == bridge.Waking:
		addItem(menu, mfDisabled, 0, string(s.Status)+"…")
	case s.Status == bridge.Paused:
		addItem(menu, 0, uintptr(wakeConsole), "唤醒并连接 Xbox")
	default:
		addItem(menu, 0, uintptr(reconnect), "重新连接主机")
		if s.Status == bridge.Connected {
			addItem(menu, 0, uintptr(sleepConsole), "让 Xbox 睡眠")
		} else if s.CanWake() {
			addItem(menu, 0, uintptr(wakeConsole), "唤醒并连接 Xbox")
		}
	}
	addItem(menu, mfSeparator, 0, "")
	var loginFlags uintptr
	if on, err := loginEnabled(loginKey); err != nil {
		loginFlags = mfDisabled
	} else if on {
		loginFlags = mfChecked
	}
	addItem(menu, loginFlags, uintptr(startAtLogin), "开机自启（登录 Windows 后）")
	addItem(menu, 0, uintptr(openLog), "打开诊断日志")
	addItem(menu, 0, uintptr(quit), "退出")
	pos := cursor()
	setForeground.Call(w.hwnd)
	// TPM_RETURNCMD | TPM_RIGHTBUTTON
	id, _, _ := trackMenu.Call(menu, 0x102, uintptr(pos.X), uintptr(pos.Y), 0, w.hwnd, 0)
	postMessage.Call(w.hwnd, 0, 0, 0)
	if id == uintptr(sleepConsole) || id == uintptr(wakeConsole) {
		w.sendPower(s.ConsoleID, id == uintptr(wakeConsole))
		return
	}
	if item, ok := items[id]; ok {
		w.selectDevice(item)
		return
	}
	w.selectOption(id)
}

func (w *window) selectOption(id uintptr) {
	if id >= sensitivityBase && id < sensitivityBase+uintptr(len(sensitivities)) {
		w.ctrl.SetMouseSensitivity(sensitivities[id-sensitivityBase].value)
		return
	}
	if id >= kbmModeBase && id < kbmModeBase+uintptr(len(kbmModes)) {
		w.ctrl.SetKBMMode(kbmModes[id-kbmModeBase].value)
		return
	}
	if id >= keyMapBase && id < keyMapBase+uintptr(len(keyMaps)) {
		if err := w.ctrl.SetXboxKeyMap(keyMaps[id-keyMapBase].value); err != nil {
			w.alert(err.Error())
		}
		return
	}
	w.act(action(id))
}
