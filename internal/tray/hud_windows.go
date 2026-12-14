package tray

import (
	"unsafe"

	"golang.org/x/sys/windows"

	"xbox-audio-bridge/internal/bridge"
	"xbox-audio-bridge/internal/config"
)

const (
	hudClassName     = "XboxAudioBridge.HUD"
	hudNativeWidth   = 476
	hudNativeHeight  = 44
	hudGamepadWidth  = 576
	hudGamepadHeight = 74
)

var (
	hudCallback = windows.NewCallback(hudProc)
	activeHUD   *hudWindow
)

type hudWindow struct {
	hwnd     uintptr
	dpi      int32
	width    int32
	height   int32
	visible  bool
	canvas   canvas
	lastMode string
	lastKey  string
}

func (h *hudWindow) create(instance uintptr) error {
	wc := windowClass{Instance: instance, Name: wide(hudClassName), Proc: hudCallback}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if atom, _, e := registerClass.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return e
	}
	activeHUD = h
	h.dpi = 96
	// WS_EX_TOPMOST | WS_EX_TRANSPARENT | WS_EX_TOOLWINDOW | WS_EX_LAYERED | WS_EX_NOACTIVATE
	const exStyle = 0x080800a8
	hwnd, _, e := createWindow.Call(exStyle, uintptr(unsafe.Pointer(wc.Name)), uintptr(unsafe.Pointer(wide(title))), 0x80000000, 0, 0, hudNativeWidth, hudNativeHeight, 0, 0, instance, 0)
	if hwnd == 0 {
		activeHUD = nil
		unregisterClass.Call(uintptr(unsafe.Pointer(wide(hudClassName))), instance)
		return e
	}
	h.hwnd = hwnd
	setLayeredAttr.Call(hwnd, 0, 236, 2) // LWA_ALPHA (~92% opacity)
	if dwmAttribute.Find() == nil {
		dark, rounded := uint32(1), uint32(2)
		dwmAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
		dwmAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&rounded)), 4)
	}
	return nil
}

func (h *hudWindow) destroy() {
	if h.hwnd != 0 {
		destroyWindow.Call(h.hwnd)
		h.hwnd = 0
	}
	if activeHUD == h {
		activeHUD = nil
		var instance windows.Handle
		windows.GetModuleHandleEx(2, nil, &instance)
		unregisterClass.Call(uintptr(unsafe.Pointer(wide(hudClassName))), uintptr(instance))
	}
	h.canvas.close()
	h.visible = false
}

func (h *hudWindow) sync(s bridge.State, closing bool) {
	if h.hwnd == 0 {
		return
	}
	shouldShow := !closing && s.KBMActive && s.KBMHUD
	if !shouldShow {
		h.hide()
		return
	}
	wLog, hLog := int32(hudNativeWidth), int32(hudNativeHeight)
	if s.KBMMode == config.KBMModeGamepad {
		wLog, hLog = hudGamepadWidth, hudGamepadHeight
	}
	sizeChanged := !h.visible || h.width != wLog || h.height != hLog
	contentChanged := sizeChanged || h.lastMode != s.KBMMode || h.lastKey != s.KBMHotkey
	h.width, h.height = wLog, hLog
	h.lastMode, h.lastKey = s.KBMMode, s.KBMHotkey
	if sizeChanged {
		h.positionAndShow()
	}
	if contentChanged {
		invalidate.Call(h.hwnd, 0, 0)
	}
}

func (h *hudWindow) hide() {
	if !h.visible || h.hwnd == 0 {
		return
	}
	h.visible = false
	showWindow.Call(h.hwnd, 0)
	h.canvas.close()
}

func (h *hudWindow) positionAndShow() {
	// Anchor top-center on the monitor containing the cursor (or primary fallback).
	p := cursor()
	packed := uintptr(uint64(uint32(p.X)) | uint64(uint32(p.Y))<<32)
	m, _, _ := monitorFromPoint.Call(packed, 2)
	var info monitorInfo
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfo.Call(m, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return
	}
	var dx, dy int32
	h.dpi = 96
	if monitorDPI.Find() == nil {
		if hr, _, _ := monitorDPI.Call(m, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))); hr == 0 && dx > 0 {
			h.dpi = dx
		}
	}
	if h.dpi == 96 && windowDPI.Find() == nil && h.hwnd != 0 {
		if d, _, _ := windowDPI.Call(h.hwnd); d > 0 {
			h.dpi = int32(d)
		}
	}
	pw := scale(h.dpi, h.width)
	ph := scale(h.dpi, h.height)
	x := info.Work.L + (info.Work.R-info.Work.L-pw)/2
	y := info.Work.T + scale(h.dpi, 14)
	h.visible = true
	// HWND_TOPMOST (-1), SWP_NOACTIVATE (0x10) | SWP_SHOWWINDOW (0x40) = 0x50.
	// Never activates the HUD so KBM foreground focus tracking stays untouched.
	setWindowPos.Call(h.hwnd, ^uintptr(0), uintptr(x), uintptr(y), uintptr(pw), uintptr(ph), 0x50)
}

func (c *canvas) prepareSize(dpi, wLog, hLog int32) bool {
	pw, ph := int(scale(dpi, wLog)), int(scale(dpi, hLog))
	if c.dpi == dpi && c.dc != 0 && c.width == pw && c.height == ph {
		return true
	}
	c.close()
	c.dpi = dpi
	c.width, c.height = pw, ph
	c.fonts = make(map[fontKey]uintptr)
	c.dc, _, _ = createDC.Call(0)
	if c.dc == 0 {
		return false
	}
	header := bitmapInfo{Size: 40, Width: int32(c.width), Height: -int32(c.height), Planes: 1, Bits: 32}
	var bits *uint32
	c.bitmap, _, _ = createDIB.Call(c.dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if c.bitmap == 0 || bits == nil {
		c.close()
		return false
	}
	c.pixels = unsafe.Slice(bits, c.width*c.height)
	c.old, _, _ = selectObject.Call(c.dc, c.bitmap)
	setBKMode.Call(c.dc, 1)
	return true
}

func (h *hudWindow) paint(s bridge.State) {
	var ps paintStruct
	dc, _, _ := beginPaint.Call(h.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer endPaint.Call(h.hwnd, uintptr(unsafe.Pointer(&ps)))
	wLog, hLog := h.width, h.height
	if wLog == 0 || hLog == 0 {
		wLog, hLog = hudNativeWidth, hudNativeHeight
	}
	if dc == 0 || !h.canvas.prepareSize(h.dpi, wLog, hLog) {
		return
	}
	c := &h.canvas
	flush.Call()
	for i := range c.pixels {
		c.pixels[i] = 0x161a1d
	}
	const yahei = "Microsoft YaHei UI"
	const segoe = "Segoe UI"
	isGamepad := s.KBMMode == config.KBMModeGamepad
	modeText := "Xbox 原生键鼠"
	if isGamepad {
		modeText = "Xbox 虚拟手柄"
	}
	// Subtle top accent line & badge pills.
	c.round(0, 0, float64(wLog), 2, 0, 0x107c10)
	c.dot(20, 22, 4.2, accent)
	c.round(136, 10, 1, 24, 0, 0x333840)
	c.round(150, 9, 154, 26, 8, 0x1e3528)
	c.round(314, 9, 148, 26, 8, 0x262a30)
	if isGamepad {
		c.round(16, 44, float64(wLog-32), 1, 0, 0x2b3036)
	}
	c.text(32, 9, 98, 26, left, primary, yahei, 13, 600, modeText)
	c.text(154, 9, 146, 26, center, accent, yahei, 12, 600, "切回电脑 "+s.KBMHotkey)
	c.text(318, 9, 140, 26, center, secondary, segoe, 12, 500, "紧急 Ctrl+Shift+Esc")
	if isGamepad {
		c.text(16, 47, wLog-32, 22, center, secondary, yahei, 11, 400, "WASD 移动 · 鼠标 视角 · 左右键 扳机 · Space A · C B · R X · Esc Menu · 方向键 十字键")
	}
	bitBlt.Call(dc, 0, 0, uintptr(c.width), uintptr(c.height), c.dc, 0, 0, 0x00cc0020)
}

func hudProc(hwnd, id, wp, lp uintptr) uintptr {
	switch id {
	case 0x0021: // WM_MOUSEACTIVATE -> MA_NOACTIVATE
		return 3
	case 0x0084: // WM_NCHITTEST -> HTTRANSPARENT
		return ^uintptr(0)
	case wmErase:
		return 1
	case wmPaint:
		if h := activeHUD; h != nil && hwnd == h.hwnd && active != nil {
			h.paint(active.ctrl.State())
			return 0
		}
	}
	v, _, _ := defWindow.Call(hwnd, id, wp, lp)
	return v
}
