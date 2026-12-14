package tray

import (
	"fmt"
	"math"
	"strings"
	"unsafe"

	"xbox-audio-bridge/internal/bridge"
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
	dc, bitmap, old, logo uintptr
	pixels                []uint32
	width, height         int
	dpi                   int32
	fonts                 map[fontKey]uintptr
}

func (c *canvas) close() {
	if c.logo != 0 {
		destroyIcon.Call(c.logo)
	}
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
	c.logo, _ = makeIcon(int(scale(dpi, 36)), normal)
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

func (c *canvas) draw(s bridge.State, hover action, drag bool, record recorder) {
	flush.Call()
	for i := range c.pixels {
		c.pixels[i] = base
	}
	const yahei = "Microsoft YaHei UI"
	const segoe = "Segoe UI"
	name := s.Console
	if name == "" {
		name = "Xbox"
	}
	label := string(s.Status)
	badge, light := uint32(0x2c3036), uint32(secondary)
	switch s.Status {
	case bridge.Connected:
		badge, light = 0x1d382a, accent
	case bridge.Error:
		badge, light = 0x442d2b, warn
	case bridge.Connecting, bridge.Reconnecting:
		badge, light = 0x3d3624, 0xf5cc78
	}
	c.round(260, 23, 88, 26, 13, badge)
	c.dot(275, 36, 3.2, light)
	c.round(20, 71, 328, 1, 0, 0x33363b)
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
	keyBadge, keyText := uint32(0x383c42), uint32(primary)
	if hover == recordHotkey || record.active {
		keyBadge, keyText = 0x30513d, accent
	}
	c.round(230, 208, 46, 22, 6, keyBadge)
	switch hover {
	case devices:
		c.round(16, footerY, 200, 36, 8, 0x2b2e33)
	case reconnect:
		c.round(220, footerY, 72, 36, 8, 0x2b2e33)
	case quit:
		c.round(296, footerY, 56, 36, 8, 0x422d2d)
	}
	// No further CPU writes to the DIB until the next GdiFlush.
	offset := uintptr(scale(c.dpi, 18))
	side := uintptr(scale(c.dpi, 36))
	drawIcon.Call(c.dc, uintptr(scale(c.dpi, 20)), offset, c.logo, side, side, 0, 0, 3)
	c.text(68, 13, 181, 26, left, primary, yahei, 17, 600, name)
	sub, subColor := "Xbox Audio Bridge", uint32(secondary)
	if s.LastError != "" {
		sub, subColor = s.LastError, warn
		if strings.Contains(sub, "login") {
			sub = "请先登录，再点击重连"
		}
	}
	c.text(68, 39, 185, 19, left, subColor, segoe, 12, 400, sub)
	c.text(284, 23, 58, 26, center, light, yahei, 12, 500, label)
	speaker := "\ue767"
	if s.Muted || s.Volume == 0 {
		speaker = "\ue74f"
	}
	c.glyph(16, 87, 40, 40, primary, 20, speaker)
	c.text(291, 87, 56, 40, right, primary, segoe, 17, 600, fmt.Sprintf("%.0f%%", 100*s.Volume))
	c.glyph(21, 138, 42, 55, ink, 20, "\ue720")
	c.text(68, 143, 206, 23, left, primary, yahei, 14, 600, "麦克风")
	mic := "已关闭"
	switch {
	case s.MicError != "":
		mic, ink = s.MicError, warn
	case s.MicActive:
		mic = "已开启 · 正在传送语音"
	case s.MicEnabled && s.Status != bridge.Connected:
		mic = "等待主机连接"
	case s.MicEnabled:
		mic = "正在开启…"
	}
	c.text(68, 166, 215, 21, left, ink, yahei, 12, 400, mic)
	c.glyph(21, 201, 42, 55, keyInk, 20, "\ue765")
	modeLabel := "原生键鼠"
	if s.KBMMode == "gamepad" {
		modeLabel = "虚拟手柄"
	}
	keyTitle, edit, detail := "键鼠控制", "改键", modeLabel+" · 快捷键 "+s.KBMHotkey
	switch {
	case record.active:
		keyTitle, edit, detail, keyInk = "录制快捷键", "取消", "请按下新快捷键… (Esc 取消)", accent
		if record.problem != "" {
			detail, keyInk = record.problem, warn
		}
	case s.KBMActive:
		detail = modeLabel + "接管中 · 按 " + s.KBMHotkey + " 交还"
	case s.KBMError != "":
		detail, keyInk = s.KBMError, warn
	}
	c.text(68, 206, 156, 23, left, primary, yahei, 14, 600, keyTitle)
	c.text(230, 208, 46, 22, center, keyText, yahei, 12, 500, edit)
	c.text(68, 229, 218, 21, left, keyInk, yahei, 12, 400, detail)
	device := s.OutputName
	if device == "" {
		device = "输出设备"
	}
	c.glyph(20, footerY, 26, 36, secondary, 15, "\ue7f6")
	c.text(50, footerY, 140, 36, left, secondary, yahei, 12, 400, device)
	c.glyph(190, footerY, 24, 36, secondary, 10, "\ue70d")
	c.glyph(222, footerY, 27, 36, secondary, 14, "\ue72c")
	c.text(250, footerY, 36, 36, center, primary, yahei, 13, 400, "重连")
	c.text(296, footerY, 56, 36, center, primary, yahei, 13, 400, "退出")
}

func (w *window) paint() {
	var ps paintStruct
	dc, _, _ := beginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	defer endPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 || !w.canvas.prepare(w.dpi) {
		return
	}
	c := &w.canvas
	c.draw(w.ctrl.State(), w.hover, w.drag, w.record)
	bitBlt.Call(dc, 0, 0, uintptr(c.width), uintptr(c.height), c.dc, 0, 0, 0x00cc0020)
}
