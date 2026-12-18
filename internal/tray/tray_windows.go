package tray

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"xboxpipe/internal/bridge"
	"xboxpipe/internal/kbm"
)

const (
	className = "XboxPipe.Flyout"
	title     = "xboxpipe"
)

type window struct {
	ctrl                             *bridge.Controller
	hwnd, taskbarCreated             uintptr
	icons                            [iconCount]uintptr
	hand, arrow                      uintptr
	dpi                              int32
	canvas                           canvas
	guide                            guideLight
	hold                             guideHold
	details, shortcuts               bool
	hud                              hudWindow
	record                           recorder
	pressed                          action
	hover                            action
	visible, drag, menuOpen, closing bool
	inactive                         time.Time
	lastTip                          string
	lastIcon                         variant
	lastError                        string
	lastStatus                       bridge.Status
	lastInputError                   string
	shownInputHint                   bool
}

// One callback for the process lifetime. Only the thread holding the
// single-instance guard enters the message pump and accesses active.
var active *window
var callback = windows.NewCallback(windowProc)

func Message(text string) {
	messageBox.Call(0, uintptr(unsafe.Pointer(wide(text))), uintptr(unsafe.Pointer(wide(title))), 0x40)
}

func Run(ctx context.Context, opts bridge.Options) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Use the same mutex as older releases so only one tray can run.
	mutex, err := windows.CreateMutex(nil, false, wide(`Local\XboxAudioBridgeTray`))
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		if h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(wide(className))), 0); h != 0 {
			postMessage.Call(h, wmShow, 0, 0)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if dpiContext.Find() == nil {
		dpiContext.Call(^uintptr(3))
	} // PER_MONITOR_AWARE_V2
	opts.Tray = true
	opts.Diagnostics = diagnosticLog()
	w := &window{ctrl: bridge.New(opts), dpi: 96}
	defer w.ctrl.Stop()
	if err = w.create(); err != nil {
		return err
	}
	defer w.destroy()
	defer w.notify(nimDelete, 0, 0, "", "")
	if err = w.refresh(nimAdd); err != nil {
		return err
	}
	hwnd := w.hwnd
	w.ctrl.OnChange(func() { postMessage.Call(hwnd, wmRefresh, 0, 0) })
	defer w.ctrl.OnChange(nil)
	w.ctrl.OnKBMStart(func() { postMessage.Call(hwnd, wmStartInput, 0, 0) })
	defer w.ctrl.OnKBMStart(nil)
	done := make(chan error, 1)
	go func() {
		done <- w.ctrl.Run(ctx)
		postMessage.Call(hwnd, wmFinished, 0, 0)
	}()
	var m msg
	for {
		n, _, e := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(n) <= 0 {
			if int32(n) < 0 {
				err = e
			}
			break
		}
		if !w.record.active {
			translateMessage.Call(uintptr(unsafe.Pointer(&m)))
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	w.ctrl.Stop()
	if runErr := <-done; runErr != nil {
		return runErr
	}
	return err
}

func (w *window) create() (err error) {
	defer func() {
		if err != nil {
			w.destroy()
		}
	}()
	size, _, _ := user.NewProc("GetSystemMetrics").Call(49) // SM_CXSMICON
	for i := range w.icons {
		if w.icons[i], err = makeIcon(int(max(16, min(64, size))), variant(i)); err != nil {
			return err
		}
	}
	w.hand, _, _ = loadCursor.Call(0, 32649)
	w.arrow, _, _ = loadCursor.Call(0, 32512)
	w.taskbarCreated, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	var instance windows.Handle
	if err = windows.GetModuleHandleEx(2, nil, &instance); err != nil {
		return err
	}
	wc := windowClass{Instance: uintptr(instance), Name: wide(className), Proc: callback, Icon: w.icons[normal], SmallIcon: w.icons[normal], Cursor: w.arrow}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if atom, _, e := registerClass.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return e
	}
	active = w
	// WS_EX_TOPMOST | WS_EX_TOOLWINDOW, WS_POPUP. Never show a taskbar button.
	hwnd, _, e := createWindow.Call(0x88, uintptr(unsafe.Pointer(wc.Name)), uintptr(unsafe.Pointer(wide(title))), 0x80000000, 0, 0, cardWidth, cardHeight, 0, 0, wc.Instance, 0)
	if hwnd == 0 {
		return e
	}
	w.hwnd = hwnd
	if dwmAttribute.Find() == nil {
		dark, rounded := uint32(1), uint32(2)
		dwmAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
		dwmAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&rounded)), 4)
	}
	if err = w.hud.create(wc.Instance); err != nil {
		return err
	}
	return nil
}

func (w *window) destroy() {
	w.animateGuide(false)
	w.hud.destroy()
	if w.hwnd != 0 {
		destroyWindow.Call(w.hwnd)
	}
	if active == w {
		active = nil
		var instance windows.Handle
		windows.GetModuleHandleEx(2, nil, &instance)
		unregisterClass.Call(uintptr(unsafe.Pointer(wide(className))), uintptr(instance))
	}
	w.canvas.close()
	for _, h := range w.icons {
		if h != 0 {
			destroyIcon.Call(h)
		}
	}
}

func (w *window) alert(info string) {
	w.notify(nimModify, nifInfo, 0, "", info)
}

func (w *window) notify(op, flags, icon uintptr, tip, info string) error {
	data := iconData{Window: w.hwnd, ID: 1, Flags: uint32(flags), Message: wmTray, Icon: icon}
	data.Size = uint32(unsafe.Sizeof(data))
	fillText(data.Tip[:], tip)
	if info != "" {
		fillText(data.Title[:], title)
		fillText(data.Info[:], info)
		data.InfoFlags = 1
	}
	if ok, _, err := notifyIcon.Call(op, uintptr(unsafe.Pointer(&data))); ok == 0 {
		return fmt.Errorf("Shell_NotifyIconW: %w", err)
	}
	return nil
}

func (w *window) refresh(op uintptr) error {
	s := w.ctrl.State()
	w.guide.change(guideState(s), time.Now())
	if w.hover.isGuide() {
		w.hover = w.flyoutHit(guideX, guideY, s)
	}
	if w.hover == reconnect && !canRetry(s) {
		w.hover = nothing
	}
	if w.pressed == guideButton && !w.hold.matches(s) {
		w.cancelPress()
	}
	if s.Status != bridge.Connected {
		w.details = false
	}
	w.hud.sync(s, w.closing)
	if w.visible {
		invalidate.Call(w.hwnd, 0, 0)
	}
	tip := fmt.Sprintf("%s · %s · 音量 %.0f%%", title, s.Status, 100*s.Volume)
	if s.Console != "" {
		tip += " · " + s.Console
	}
	if s.Muted {
		tip += " · 已静音"
	}
	switch {
	case s.MicError != "":
		tip += " · 麦克风错误"
	case s.MicActive:
		tip += fmt.Sprintf(" · 麦克风开 (%d 包)", s.MicPacketsSent)
	case s.MicEnabled:
		tip += " · 等待开麦"
	default:
		tip += " · 麦克风关"
	}
	key := shortcutText(s, kbm.ControlToggle)
	if s.KBMActive {
		tip += " · 键鼠接管中 (" + key + " 交还)"
	} else {
		tip += " · 键鼠关"
	}
	info := ""
	if s.KBMActive && !w.shownInputHint {
		info = "键鼠已接管 Xbox。按 " + key + " 交还电脑，紧急释放请按 Ctrl+Shift+Esc。"
		w.shownInputHint = true
	}
	if s.Status == bridge.Paused && w.lastStatus != bridge.Paused {
		info = "串流已断开，Xbox 报告已休眠或关机。轻点面板上的 Xbox 键可唤醒并连接。"
	}
	if (s.Status == bridge.Error || s.Status == bridge.PowerFailed || s.Status == bridge.Connected) && s.LastError != "" && s.LastError != w.lastError {
		info = s.LastError
		if strings.Contains(info, "请重新登录") {
			info += "。请在终端运行 xboxpipe.exe login，登录后点击「重连」。"
		}
	}
	w.lastStatus, w.lastError = s.Status, s.LastError
	if s.KBMError != "" && s.KBMError != w.lastInputError && !w.record.active {
		info = s.KBMError
	}
	w.lastInputError = s.KBMError
	icon := iconFor(s)
	if op == nimModify && tip == w.lastTip && icon == w.lastIcon && info == "" {
		return nil
	}
	flags := uintptr(nifMessage | nifTip | nifIcon)
	if info != "" {
		flags |= nifInfo
	}
	if err := w.notify(op, flags, w.icons[icon], tip, info); err != nil {
		return err
	}
	w.lastTip, w.lastIcon = tip, icon
	return nil
}

func (w *window) show() {
	if w.closing {
		return
	}
	w.position()
	w.guideMotionPreference()
	w.visible = true
	w.ctrl.SetPanelOpen(true)
	showWindow.Call(w.hwnd, 5)
	setForeground.Call(w.hwnd)
	invalidate.Call(w.hwnd, 0, 0)
}
func (w *window) hide() {
	if w.record.active {
		w.recordHotkey(kbm.ControlNone)
	}
	w.cancelPress()
	if !w.visible {
		return
	}
	w.visible = false
	w.ctrl.SetPanelOpen(false)
	w.animateGuide(false)
	w.details, w.shortcuts = false, false
	w.hover = nothing
	showWindow.Call(w.hwnd, 0)
	w.canvas.close()
}

func (w *window) sendPower(consoleID string, wake bool) {
	if err := w.ctrl.RequestPower(consoleID, wake); err != nil {
		w.alert(err.Error())
	}
}

func (w *window) act(a action) {
	if w.closing {
		return
	}
	switch a {
	case show:
		w.show()
	case toggleDetails:
		w.details = !w.details && w.ctrl.State().Status == bridge.Connected
		invalidate.Call(w.hwnd, 0, 0)
	case mute:
		w.ctrl.SetMuted(!w.ctrl.Muted())
	case microphone:
		w.ctrl.SetMicEnabled(!w.ctrl.MicEnabled())
	case keyboardMouse:
		if s := w.ctrl.State(); !s.KBMEnabled && s.Status == bridge.Connected {
			w.hide()
		}
		w.ctrl.ToggleKBM()
	case editShortcuts:
		w.details = false
		w.shortcuts = !w.shortcuts
		w.hover = nothing
		if !w.visible {
			w.show()
		}
		invalidate.Call(w.hwnd, 0, 0)
	case recordHotkey, recordLouder, recordQuieter, recordMute, recordMic:
		w.details = false
		if !w.visible {
			w.show()
		}
		target := a.binding()
		if w.record.active {
			target = kbm.ControlNone
		}
		w.recordHotkey(target)
	case devices:
		w.outputMenu()
	case toggleHUD:
		w.ctrl.SetKBMHUD(!w.ctrl.KBMHUD())
	case connectConsole:
		if w.ctrl.State().Status == bridge.Idle {
			w.ctrl.Reconnect()
		}
	case reconnect:
		if canRetry(w.ctrl.State()) {
			w.ctrl.Reconnect()
		}
	case startAtLogin:
		if err := toggleLogin(); err != nil {
			w.alert("无法更改开机自启设置：" + err.Error())
		}
	case openLog:
		if err := w.openLog(); err != nil {
			w.alert("无法打开诊断日志：" + err.Error())
		}
	case more:
		w.menu()
	case quit:
		w.closing = true
		w.hud.hide()
		w.hide()
		w.ctrl.Stop()
	}
}

func windowProc(hwnd, id, wp, lp uintptr) uintptr {
	w := active
	if w != nil && hwnd == w.hwnd && hwnd != 0 {
		if id != 0 && id == w.taskbarCreated {
			w.refresh(nimAdd)
			return 0
		}
		switch id {
		case wmTray:
			switch lp {
			case wmMoveMouse:
				if w.ctrl.MicEnabled() {
					w.refresh(nimModify)
				}
			case wmLeftUp:
				// Open on button-up so Explorer can drag the tray icon out of
				// the Windows 11 overflow area onto the taskbar without focus loss.
				if w.visible || time.Since(w.inactive) < 400*time.Millisecond {
					w.hide()
				} else {
					w.show()
				}
			case wmRightUp:
				w.menu()
			case 0x401, 0x405:
				w.show() // NIN_KEYSELECT, NIN_BALLOONUSERCLICK
			}
			return 0
		case wmShow:
			w.show()
			return 0
		case wmRefresh:
			w.refresh(nimModify)
			return 0
		case wmStartInput:
			if !w.closing && !w.record.active && !w.menuOpen {
				w.hide()
				w.ctrl.SetKBMEnabled(true)
			}
			return 0
		case wmFinished:
			postQuit.Call(0)
			return 0
		case wmClose:
			w.act(quit)
			return 0
		case wmEndSession:
			if wp != 0 {
				w.act(quit)
			}
		case wmErase:
			return 1
		case wmPaint:
			w.paint()
			return 0
		case wmTimer:
			if wp == guideTimer && w.guide.timer && w.visible {
				if w.pressed == guideButton {
					w.advanceGuide(time.Now(), false)
				}
				r := guideRect(w.dpi)
				invalidate.Call(hwnd, uintptr(unsafe.Pointer(&r)), 0)
				return 0
			}
		case wmActivate:
			if uint16(wp) == 0 && w.visible && !w.menuOpen {
				w.inactive = time.Now()
				w.hide()
			}
		case wmDPIChanged:
			w.dpi = int32(uint16(wp))
			if w.visible {
				postMessage.Call(hwnd, wmShow, 0, 0)
			}
			return 0
		case wmKey, wmKeyUp, wmSysKey, wmSysKeyUp:
			if w.record.active {
				w.recordKey(id, wp, lp)
				return 0
			}
			if id != wmKey {
				break
			}
			if wp == 27 && w.pressed != nothing {
				w.cancelPress()
				return 0
			}
			if w.details {
				if wp == 27 {
					w.act(toggleDetails)
				}
				return 0
			}
			if w.shortcuts {
				if wp == 27 {
					w.act(editShortcuts)
				}
				return 0
			}
			switch wp {
			case 27:
				w.hide()
			case 'M':
				w.act(mute)
			case 'V':
				w.act(microphone)
			case 37, 40:
				w.ctrl.SetVolume(w.ctrl.Volume() - .05)
			case 38, 39:
				w.ctrl.SetVolume(w.ctrl.Volume() + .05)
			}
			return 0
		case wmWheel:
			if w.details || w.shortcuts {
				return 0
			}
			w.ctrl.SetVolume(w.ctrl.Volume() + float64(int16(wp>>16))/120*.05)
			return 0
		case wmLeftDown, wmLeftUp, wmMoveMouse:
			x, y := w.toLogical(int(int16(lp)), int(int16(lp>>16)))
			w.mouse(id, x, y)
			return 0
		case wmCaptureChanged:
			w.drag = false
			w.pressed = nothing
			w.hold = guideHold{}
			invalidate.Call(hwnd, 0, 0)
		case wmLeave:
			if w.pressed == guideButton {
				w.cancelPress()
			}
			w.hover = nothing
			invalidate.Call(hwnd, 0, 0)
		}
	}
	v, _, _ := defWindow.Call(hwnd, id, wp, lp)
	return v
}

func (w *window) toLogical(px, py int) (int, int) {
	var r rect
	if w.hwnd != 0 {
		if ok, _, _ := clientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r))); ok != 0 && r.R > 0 && r.B > 0 {
			return px * cardWidth / int(r.R), py * cardHeight / int(r.B)
		}
	}
	dpi := int(w.dpi)
	if dpi <= 0 {
		dpi = 96
	}
	return px * 96 / dpi, py * 96 / dpi
}

func (w *window) mouse(id uintptr, x, y int) {
	s := w.ctrl.State()
	a := w.flyoutHit(x, y, s)
	if w.pressed == guideButton {
		if a != guideButton || !w.hold.matches(s) {
			w.cancelPress()
		} else if id == wmLeftUp {
			w.advanceGuide(time.Now(), true)
			return
		}
	}
	// Finish clicks on release so dragging off a key cancels the action.
	if id == wmLeftUp && w.pressed != nothing {
		pressed := w.pressed
		target := w.hold.id
		w.cancelPress()
		if a != pressed {
			return
		}
		if a == wakeConsole {
			if s.ConsoleID == target {
				w.sendPower(target, true)
			}
		} else {
			w.act(a)
		}
		return
	}
	if id == wmLeftDown {
		if w.record.active && a.binding() != w.record.target {
			w.recordHotkey(kbm.ControlNone)
			return
		}
		switch a {
		case keyboardMouse, editShortcuts, guideButton, connectConsole, wakeConsole, reconnect, quit, more, devices:
			w.pressed = a
			setCapture.Call(w.hwnd)
			if a == guideButton {
				w.hold = guideHold{start: time.Now(), id: s.ConsoleID}
				w.animateGuide(true)
			} else if a == wakeConsole {
				w.hold = guideHold{id: s.ConsoleID}
			}
			invalidate.Call(w.hwnd, 0, 0)
			return
		}
		if a == header {
			releaseCapture.Call()
			sendMessage.Call(w.hwnd, wmNCLButtonDown, htCaption, 0)
			return
		}
		if a != slider {
			w.act(a)
			return
		}
		w.drag = true
		setCapture.Call(w.hwnd)
	}
	if w.drag {
		gain := gainAt(x)
		if gain > 0 && w.ctrl.Muted() {
			w.ctrl.SetMuted(false)
		}
		w.ctrl.SetVolume(gain)
		invalidate.Call(w.hwnd, 0, 0)
		if id == wmLeftUp {
			w.drag = false
			releaseCapture.Call()
		}
	}
	if a != w.hover {
		w.hover = a
		e := struct {
			Size, Flags uint32
			Window      uintptr
			Time        uint32
		}{Flags: 2, Window: w.hwnd}
		e.Size = uint32(unsafe.Sizeof(e))
		trackMouse.Call(uintptr(unsafe.Pointer(&e)))
		invalidate.Call(w.hwnd, 0, 0)
	}
	if a != nothing && a != header {
		setCursor.Call(w.hand)
	} else {
		setCursor.Call(w.arrow)
	}
}
