package tray

import (
	"fmt"
	"math"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
)

const (
	hudClassName     = "XboxPipe.HUD"
	hudNativeWidth   = 588
	hudNativeHeight  = 72
	hudGamepadWidth  = 588
	hudGamepadHeight = 94
	hudVoiceTimer    = 1
	hudVoiceDuration = 2 * time.Second
)

var (
	hudCallback = windows.NewCallback(hudProc)
	activeHUD   *hudWindow
)

type hudSnapshot struct {
	mode        string
	captured    bool
	connected   bool
	hotkeys     kbm.Hotkeys
	unavailable [kbm.ControlCount]bool
	volPct      int
	latency     string
	muted       bool
	micEnabled  bool
	micActive   bool
	micErr      bool
}

func latencyText(rtt time.Duration) string {
	switch {
	case rtt <= 0:
		return "-- ms"
	case rtt < 100*time.Microsecond:
		return "<0.1 ms"
	case rtt < 10*time.Millisecond:
		const step = 100 * time.Microsecond
		tenths := rtt.Round(step) / step
		return fmt.Sprintf("%d.%d ms", tenths/10, tenths%10)
	default:
		return fmt.Sprintf("%d ms", rtt.Round(time.Millisecond).Milliseconds())
	}
}

func snapshotHUD(s bridge.State) hudSnapshot {
	return hudSnapshot{
		mode:        s.KBMMode,
		captured:    s.KBMActive,
		connected:   s.Status == bridge.Connected,
		hotkeys:     s.Hotkeys,
		unavailable: s.HotkeyUnavailable,
		volPct:      int(math.Round(100 * s.Volume)),
		latency:     latencyText(s.NetworkRTT),
		muted:       s.Muted,
		micEnabled:  s.MicEnabled,
		micActive:   s.MicActive,
		micErr:      s.MicError != "",
	}
}

type hudWindow struct {
	hwnd    uintptr
	dpi     int32
	width   int32
	height  int32
	visible bool
	timer   bool
	canvas  canvas
	last    hudSnapshot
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
	setLayeredAttr.Call(hwnd, 0, 238, 2) // LWA_ALPHA (~93% opacity)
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

func hudHints(s bridge.State) (string, string) {
	volume := "音量+ " + compactKey(s, kbm.ControlVolUp) + "  ·  音量− " + compactKey(s, kbm.ControlVolDown)
	voice := "静音 " + compactKey(s, kbm.ControlMute) + "  ·  开关麦 " + compactKey(s, kbm.ControlMic)
	exit := "紧急退出 Ctrl+Shift+Esc"
	// The default bindings fit on one line. Split longer bindings and
	// put emergency release alongside the shorter pair.
	if utf8.RuneCountInString(volume+voice) > 65 {
		if len(volume) > len(voice) {
			return volume, voice + "  ·  " + exit
		}
		return volume + "  ·  " + exit, voice
	}
	return volume + "  ·  " + voice + "  ·  " + exit, ""
}

func hudSize(s bridge.State) (int32, int32) {
	width, height := int32(hudNativeWidth), int32(hudNativeHeight)
	if s.KBMActive && s.KBMMode == config.KBMModeGamepad {
		width, height = hudGamepadWidth, hudGamepadHeight
	}
	hints, extra := hudHints(s)
	if extra != "" {
		height += 22
		if n := max(utf8.RuneCountInString(hints), utf8.RuneCountInString(extra)); n > 80 {
			width += int32(n-80) * 8
		}
	}
	if n := utf8.RuneCountInString(compactKey(s, kbm.ControlToggle)); n > 10 {
		width += int32(n-10) * 9
	}
	return width, height
}

func (h *hudWindow) sync(s bridge.State, closing bool) {
	if h.hwnd == 0 {
		return
	}
	remaining := time.Until(s.LastAudioShortcut.Add(hudVoiceDuration))
	if closing || !s.KBMHUD || !s.KBMActive && remaining <= 0 {
		h.hide()
		return
	}
	if !s.KBMActive {
		// A global shortcut gives brief feedback without taking focus.
		// Subsequent state changes (e.g. microphone startup) must not
		// extend the timeout past the last key press.
		id, _, _ := setTimer.Call(h.hwnd, hudVoiceTimer, uintptr(remaining.Milliseconds()+1), 0)
		h.timer = id != 0
		if !h.timer {
			h.hide()
			return
		}
	} else if h.timer {
		killTimer.Call(h.hwnd, hudVoiceTimer)
		h.timer = false
	}
	wLog, hLog := hudSize(s)
	snap := snapshotHUD(s)
	sizeChanged := !h.visible || h.width != wLog || h.height != hLog
	contentChanged := sizeChanged || h.last != snap
	h.width, h.height = wLog, hLog
	h.last = snap
	if sizeChanged {
		h.positionAndShow()
	}
	if contentChanged {
		invalidate.Call(h.hwnd, 0, 0)
	}
}

func (h *hudWindow) hide() {
	if h.timer {
		killTimer.Call(h.hwnd, hudVoiceTimer)
		h.timer = false
	}
	if !h.visible || h.hwnd == 0 {
		return
	}
	h.visible = false
	showWindow.Call(h.hwnd, 0)
	h.canvas.close()
}

func (h *hudWindow) positionAndShow() {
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

func (h *hudWindow) draw(s bridge.State) {
	wLog, hLog := h.width, h.height
	if wLog == 0 || hLog == 0 {
		wLog, hLog = hudNativeWidth, hudNativeHeight
	}
	if !h.canvas.prepareSize(h.dpi, wLog, hLog) {
		return
	}
	c := &h.canvas
	flush.Call()
	for i := range c.pixels {
		c.pixels[i] = 0x161a1d
	}
	const yahei = "Microsoft YaHei UI"
	const segoe = "Segoe UI"
	isGamepad := s.KBMActive && s.KBMMode == config.KBMModeGamepad
	modeText := "Xbox 原生键鼠"
	toggle := "切回电脑 "
	if !s.KBMActive {
		modeText, toggle = "串流语音", "接管键鼠 "
	} else if isGamepad {
		modeText = "Xbox 虚拟手柄"
	}

	// Top Xbox green accent bar & divider line.
	c.round(0, 0, float64(wLog), 2, 0, 0x107c10)
	c.dot(20, 22, 4.2, accent)
	c.round(127, 10, 1, 24, 0, 0x333840)

	// Volume
	volBg, volFg := uint32(0x252930), uint32(primary)
	volGlyph := "\ue767"
	volText := fmt.Sprintf("%.0f%%", 100*s.Volume)
	if s.Muted || s.Volume == 0 {
		volBg, volFg = 0x36282a, warn
		volGlyph = "\ue74f"
		if s.Muted {
			volText = "静音"
		}
	}
	c.round(138, 9, 82, 26, 8, volBg)

	// Microphone
	micBg, micFg := uint32(0x252930), uint32(secondary)
	micText := "麦关"
	switch {
	case s.MicError != "":
		micBg, micFg, micText = 0x442d2b, warn, "麦异常"
	case s.MicActive:
		micBg, micFg, micText = 0x1e3528, accent, "麦开"
	case s.MicEnabled && s.Status != bridge.Connected:
		micBg, micFg, micText = 0x3d3624, 0xf5cc78, "麦待连"
	case s.MicEnabled:
		micBg, micFg, micText = 0x3d3624, 0xf5cc78, "开麦中"
	}
	c.round(228, 9, 82, 26, 8, micBg)

	// Network RTT and return shortcut
	c.round(318, 9, 100, 26, 8, 0x252930)
	c.round(426, 9, float64(wLog-442), 26, 8, 0x1e3528)

	// Separator between status row and shortcut hint row.
	c.round(16, 43, float64(wLog-32), 1, 0, 0x2b3036)

	// Text & icons (after all pixel writes).
	c.text(30, 9, 94, 26, left, primary, yahei, 12, 600, modeText)

	c.glyph(144, 9, 22, 26, volFg, 14, volGlyph)
	c.text(166, 9, 48, 26, center, volFg, segoe, 13, 600, volText)

	c.glyph(234, 9, 22, 26, micFg, 14, "\ue720")
	c.text(256, 9, 48, 26, center, micFg, yahei, 12, 600, micText)

	c.text(324, 9, 34, 26, center, secondary, yahei, 12, 400, "延迟")
	c.text(358, 9, 54, 26, center, primary, segoe, 13, 600, latencyText(s.NetworkRTT))
	c.text(432, 9, wLog-454, 26, center, accent, yahei, 12, 600, toggle+compactKey(s, kbm.ControlToggle))

	hints, extra := hudHints(s)
	c.text(16, 47, wLog-32, 20, center, secondary, yahei, 11, 400, hints)
	if extra != "" {
		c.text(16, 69, wLog-32, 20, center, secondary, yahei, 11, 400, extra)
	}

	// Row 3 (gamepad mode only): quick keymap reminder.
	if isGamepad {
		c.text(16, hLog-25, wLog-32, 20, center, 0x828891, yahei, 11, 400, "WASD 移动 · 鼠标 视角 · 左右键 扳机 · Space A · C B · R X · Esc Menu · 方向键 十字键")
	}
}

func (h *hudWindow) paint(s bridge.State) {
	var ps paintStruct
	dc, _, _ := beginPaint.Call(h.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer endPaint.Call(h.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	h.draw(s)
	if h.canvas.dc != 0 {
		bitBlt.Call(dc, 0, 0, uintptr(h.canvas.width), uintptr(h.canvas.height), h.canvas.dc, 0, 0, 0x00cc0020)
	}
}

func hudProc(hwnd, id, wp, lp uintptr) uintptr {
	switch id {
	case wmTimer:
		if h := activeHUD; h != nil && hwnd == h.hwnd && h.timer && wp == hudVoiceTimer && active != nil {
			h.sync(active.ctrl.State(), active.closing)
			return 0
		}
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
