package tray

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unsafe"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/kbm"
)

const (
	base      = 0x191b1e
	primary   = 0xf4f6f7
	secondary = 0xa8adb6
	accent    = 0x62dd84
	warn      = 0xffac92
	left      = 0
	center    = 1
	right     = 2
)

type fontKey struct {
	face         string
	size, weight int
}
type canvas struct {
	dc, bitmap, old uintptr
	guide           []guidePixel
	pixels          []uint32
	width, height   int
	dpi             int32
	fonts           map[fontKey]uintptr
}

func (c *canvas) close() {
	if c.dc != 0 {
		selectObject.Call(c.dc, c.old)
		deleteDC.Call(c.dc)
	}
	if c.bitmap != 0 {
		deleteObject.Call(c.bitmap)
	}
	for _, h := range c.fonts {
		deleteObject.Call(h)
	}
	*c = canvas{}
}

func (c *canvas) prepare(dpi int32) bool {
	if c.dpi == dpi && c.dc != 0 {
		return true
	}
	c.close()
	c.dpi = dpi
	c.width, c.height = int(scale(dpi, cardWidth)), int(scale(dpi, cardHeight))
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

// Rasterize the small rounded controls into the top-down DIB before
// submitting text to GDI. Only the one-pixel edge needs alpha blending.
func (c *canvas) round(x, y, width, height, radius float64, color uint32) {
	if width <= 0 {
		return
	}
	s := float64(c.dpi) / 96
	x, y, width, height = x*s, y*s, width*s, height*s
	r := min(radius*s, width/2, height/2)
	for j := max(0, int(y)); j < min(c.height, int(math.Ceil(y+height))); j++ {
		py := float64(j) + .5
		dy := max(0, y+r-py, py-(y+height-r))
		for i := max(0, int(x)); i < min(c.width, int(math.Ceil(x+width))); i++ {
			px := float64(i) + .5
			dx := max(0, x+r-px, px-(x+width-r))
			a := int(256 * (r + .5 - math.Sqrt(dx*dx+dy*dy)))
			k := j*c.width + i
			if a >= 256 || r == 0 {
				c.pixels[k] = color
			} else if a > 0 {
				u, v := uint32(a), uint32(256-a)
				bg := c.pixels[k]
				rb := ((bg&0xff00ff)*v + (color&0xff00ff)*u) >> 8 & 0xff00ff
				g := ((bg&0xff00)*v + (color&0xff00)*u) >> 8 & 0xff00
				c.pixels[k] = rb | g
			}
		}
	}
}
func (c *canvas) dot(x, y, r float64, color uint32) { c.round(x-r, y-r, 2*r, 2*r, r, color) }

func (c *canvas) text(x, y, w, h int32, align uintptr, fg uint32, face string, size, weight int, text string) {
	key := fontKey{face, size, weight}
	font := c.fonts[key]
	if font == 0 {
		font, _, _ = createFont.Call(uintptr(-scale(c.dpi, int32(size))), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide(face))))
		if font != 0 {
			c.fonts[key] = font
		}
	}
	prev, _, _ := selectObject.Call(c.dc, font)
	defer selectObject.Call(c.dc, prev)
	setTextColor.Call(c.dc, uintptr(fg>>16|fg&0xff00|fg<<16&0xff0000))
	r := rect{scale(c.dpi, x), scale(c.dpi, y), scale(c.dpi, x+w), scale(c.dpi, y+h)}
	// DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX | DT_END_ELLIPSIS
	drawText.Call(c.dc, uintptr(unsafe.Pointer(wide(text))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), align|0x24|0x800|0x8000)
}
func (c *canvas) glyph(x, y, w, h int32, color uint32, size int, g string) {
	c.text(x, y, w, h, center, color, "Segoe MDL2 Assets", size, 400, g)
}

func (c *canvas) switchRow(y float64, hover, enabled, active bool) uint32 {
	row, ink := uint32(0x25282d), uint32(secondary)
	if hover {
		row = 0x2d3036
	}
	if active {
		row, ink = 0x1e3528, accent
		if hover {
			row = 0x23432f
		}
	}
	c.round(16, y, 336, 55, 12, row)
	if enabled {
		toggle := uint32(0x9cae9e)
		if active {
			toggle = accent
		}
		c.round(293, y+16.5, 42, 22, 11, toggle)
		c.dot(324, y+27.5, 7.5, 0x122417)
	} else {
		c.round(293, y+16.5, 42, 22, 11, 0x8e939e)
		c.round(294.3, y+17.8, 39.4, 19.4, 10, row)
		c.dot(304, y+27.5, 6.5, 0xe0e3e8)
	}
	return ink
}

// Recessed round function keys echo the finish of the guide button.
func (c *canvas) functionKey(x, y float64, hover bool, tint uint32) {
	rim, top, face := uint32(0x41454a), uint32(0x464b50), uint32(0x2c3035)
	if hover {
		rim, top, face = tint, blendGuide(top, tint, .26), blendGuide(face, tint, .13)
	}
	c.dot(x, y+1, 18.5, 0x0d0f11)
	c.dot(x, y, 18.5, rim)
	c.dot(x, y, 17.3, 0x101215)
	c.dot(x, y-.5, 15.8, top)
	c.dot(x, y+.3, 15.1, face)
}

func headerLine(s bridge.State, hover action, details bool, progress float64) (string, uint32) {
	if progress > 0 {
		return "按住让主机睡眠 · 松开取消", accent
	}
	switch hover {
	case guideButton:
		tap := "轻点查看详情"
		if details {
			tap = "轻点返回"
		}
		if s.ConsoleID != "" {
			tap += " · 长按 1.5 秒睡眠"
		}
		return tap, primary
	case connectConsole:
		return "连接 Xbox（可能唤醒主机）", accent
	case wakeConsole:
		return "轻点唤醒并连接", accent
	case reconnect:
		return "重新连接主机", primary
	case quit:
		return "退出 xboxpipe", warn
	case more:
		return "更多选项", primary
	}
	if s.ConfirmingPower {
		return "正在确认主机是否休眠…", secondary
	}
	if s.LastError != "" {
		return s.LastError, warn
	}
	switch s.Status {
	case bridge.Idle:
		return "轻点 Xbox 键连接，可能唤醒主机", secondary
	case bridge.Preparing, bridge.Reconnecting:
		label := "正在准备串流"
		if s.Status == bridge.Reconnecting {
			label = "正在重试串流"
		}
		if strings.EqualFold(s.ConsoleStatus.Power, "On") {
			label = "已开机 · " + label
		}
		return fmt.Sprintf("%s %d 秒", label, s.StreamWait/time.Second), secondary
	case bridge.Connected:
		if details {
			return consoleSummary(s), secondary
		}
		line := "延迟 " + latencyText(s.NetworkRTT)
		if s.StatusUnavailable {
			line += " · 主机信息不可用"
		} else if s.ConsoleStatus.Total > 0 {
			line += fmt.Sprintf("  ·  %.1f GiB 可用", float64(s.ConsoleStatus.Free)/gib)
		}
		return line, secondary
	case bridge.Paused, bridge.Disconnected:
		if s.CanWake() {
			return "轻点 Xbox 键唤醒", secondary
		}
	case bridge.Error, bridge.PowerFailed:
		return string(s.Status), warn
	}
	return string(s.Status), secondary
}

func (c *canvas) draw(s bridge.State, w *window, frame guideFrame) {
	hover, details := w.hover, w.details && s.Status == bridge.Connected
	shortcuts := w.shortcuts && !details
	flush.Call()
	for i := range c.pixels {
		c.pixels[i] = base
	}
	const yahei = "Microsoft YaHei UI"
	name := s.Console
	if name == "" {
		name = "Xbox"
	}
	c.drawGuide(frame)
	if s.Status != bridge.Idle {
		c.functionKey(retryX, guideY, hover == reconnect, accent)
	}
	c.functionKey(quitX, guideY, hover == quit, warn)
	if !shortcuts {
		c.functionKey(quitX, footerY+18, hover == more, accent)
	}
	c.round(20, 71, 328, 1, 0, 0x33363b)
	if shortcuts {
		c.drawShortcuts(s, w)
	} else {
		deviceBG := uint32(0x212428)
		if hover == devices {
			deviceBG = 0x303439
		}
		c.round(16, footerY, 288, 36, 18, deviceBG)
		if details {
			c.drawDetails(s)
		} else {
			c.drawControls(s, w)
		}
	}
	// No further CPU writes to the DIB until the next GdiFlush.
	c.text(68, 13, 190, 26, left, primary, yahei, 17, 600, name)
	sub, subColor := headerLine(s, hover, details, frame.progress)
	if shortcuts && frame.progress == 0 && !hover.isGuide() && hover != quit && hover != reconnect {
		sub, subColor = "快捷键设置 · 点击录制", secondary
	}
	c.text(68, 39, 193, 19, left, subColor, yahei, 12, 400, sub)
	retryInk, quitInk := uint32(primary), uint32(primary)
	if !canRetry(s) {
		retryInk = 0x656b71
	} else if hover == reconnect {
		retryInk = accent
	}
	if hover == quit {
		quitInk = warn
	}
	if s.Status != bridge.Idle {
		c.glyph(retryX-18, guideY-18, 36, 36, retryInk, 15, "\ue72c")
	}
	c.glyph(quitX-18, guideY-18, 36, 36, quitInk, 13, "\ue8bb")
	if shortcuts {
		return
	}
	device := s.OutputName
	if device == "" {
		device = "输出设备"
	}
	c.glyph(23, footerY, 26, 36, secondary, 15, "\ue7f6")
	c.text(54, footerY, 212, 36, left, primary, yahei, 12, 400, device)
	c.glyph(266, footerY, 30, 36, secondary, 11, "\ue70d")
	c.glyph(quitX-18, footerY, 36, 36, primary, 15, "\ue700")
}

func (c *canvas) drawControls(s bridge.State, w *window) {
	hover, drag := w.hover, w.drag
	const yahei = "Microsoft YaHei UI"
	const segoe = "Segoe UI"
	bar := uint32(accent)
	if s.Muted {
		bar = 0x92989f
	}
	if hover == mute || s.Muted {
		c.round(16, 87, 40, 40, 10, 0x32363a)
	}
	const span = sliderRight - sliderLeft
	thumb := sliderLeft + span*s.Volume/2
	c.round(sliderLeft, 104.5, span, 5, 2.5, 0x494e54)
	c.round(sliderLeft, 104.5, thumb-sliderLeft, 5, 2.5, bar)
	c.round(sliderLeft+span/2-1, 115, 2, 5, 1, 0x828891)
	c.dot(thumb, 107, 10.3, 0x111315)
	c.dot(thumb, 107, 9, 0xe6ebee)
	radius := 5.
	if hover == slider || drag {
		radius = 6.5
	}
	if !s.Muted {
		bar = 0x107c10
	}
	c.dot(thumb, 107, radius, bar)
	ink := c.switchRow(138, hover == microphone, s.MicEnabled, s.MicActive)
	keyInk := c.switchRow(201, hover == keyboardMouse, s.KBMEnabled, s.KBMActive)
	speaker := "\ue767"
	if s.Muted || s.Volume == 0 {
		speaker = "\ue74f"
	}
	c.glyph(16, 87, 40, 40, primary, 20, speaker)
	c.text(291, 87, 56, 40, right, primary, segoe, 17, 600, fmt.Sprintf("%.0f%%", 100*s.Volume))
	c.glyph(21, 138, 42, 55, ink, 20, "\ue720")
	c.text(68, 143, 206, 23, left, primary, yahei, 14, 600, "串流麦克风")
	mic := "已关闭"
	switch {
	case s.MicError != "":
		mic, ink = s.MicError, warn
	case s.MicActive:
		mic = "已开启 · 正在传送语音"
	case s.MicEnabled && s.Status != bridge.Connected:
		mic = "等待串流就绪"
	case s.MicEnabled:
		mic = "正在开启…"
	}
	c.text(68, 166, 215, 21, left, ink, yahei, 12, 400, mic)
	c.glyph(21, 201, 42, 55, keyInk, 20, "\ue765")
	c.text(68, 206, 206, 23, left, primary, yahei, 14, 600, "串流键鼠")
	input := "已关闭"
	if s.KBMActive {
		input = "已开启 · 正在控制 Xbox"
	} else if s.KBMError != "" {
		input, keyInk = s.KBMError, warn
	}
	c.text(68, 229, 215, 21, left, keyInk, yahei, 12, 400, input)
}

func (c *canvas) drawShortcuts(s bridge.State, w *window) {
	const yahei = "Microsoft YaHei UI"
	for a := kbm.ControlToggle; a < kbm.ControlCount; a++ {
		y := float64(shortcutTop(a))
		bg := uint32(0x25282d)
		if w.hover == recordingActions[a] {
			bg = 0x303439
		}
		if w.record.active && w.record.target == a {
			bg = 0x1e3528
		}
		c.round(16, y, 336, shortcutHeight, 9, bg)
	}
	back := uint32(0x212428)
	if w.hover == editShortcuts {
		back = 0x303439
	}
	c.round(16, footerY, 336, 36, 18, back)
	for a := kbm.ControlToggle; a < kbm.ControlCount; a++ {
		y := int32(shortcutTop(a))
		key, ink := shortcutText(s, a), uint32(secondary)
		if s.HotkeyUnavailable[a] || s.Hotkeys[a].VK == 0 {
			ink = warn
		}
		if w.record.active && w.record.target == a {
			key, ink = "请按下新快捷键…", accent
		}
		c.text(30, y, 86, shortcutHeight, left, primary, yahei, 13, 500, a.Label())
		c.text(116, y, 202, shortcutHeight, right, ink, yahei, 12, 500, key)
		c.glyph(320, y, 26, shortcutHeight, ink, 12, "\ue70f")
	}
	label, ink := "返回首页", uint32(primary)
	if w.record.active {
		label, ink = w.record.prompt()
	}
	c.glyph(22, footerY, 28, 36, ink, 14, "\ue72b")
	c.text(56, footerY, 280, 36, left, ink, yahei, 12, 500, label)
}

func (w *window) paint() {
	var ps paintStruct
	dc, _, _ := beginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer endPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 || !w.canvas.prepare(w.dpi) {
		return
	}
	c := &w.canvas
	s, now := w.ctrl.State(), time.Now()
	w.guide.change(guideState(s), now)
	level, animating := w.guide.intensity(now)
	frame := guideFrame{level: level, progress: w.hold.progress(now), fault: w.guide.status == bridge.Error, hover: w.hover.isGuide()}
	w.animateGuide(animating || w.pressed == guideButton)
	if r := guideRect(w.dpi); c.guide != nil && ps.Area == r {
		flush.Call()
		c.drawGuide(frame)
		bitBlt.Call(dc, uintptr(r.L), uintptr(r.T), uintptr(r.R-r.L), uintptr(r.B-r.T), c.dc, uintptr(r.L), uintptr(r.T), 0x00cc0020)
		return
	}
	c.draw(s, w, frame)
	bitBlt.Call(dc, 0, 0, uintptr(c.width), uintptr(c.height), c.dc, 0, 0, 0x00cc0020)
}
