package tray

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/xal"
)

func TestFlyoutPlacement(t *testing.T) {
	for _, tc := range []struct {
		work rect
		p    point
		dpi  int32
	}{
		{rect{0, 0, 1920, 1032}, point{1912, 1061}, 96},
		{rect{-2560, -180, 0, 1200}, point{-201, 1220}, 144},
		{rect{0, 64, 1920, 1080}, point{1880, 30}, 120},
		{rect{-1800, 0, -90, 1200}, point{-40, 1010}, 192},
		{rect{70, 0, 1600, 900}, point{26, 70}, 96},
		{rect{0, 0, 1600, 900}, point{1540, 784}, 96},
	} {
		w, p, d := tc.work, tc.p, tc.dpi
		r := place(p, w, d)
		if r.L < w.L || r.T < w.T || r.R > w.R || r.B > w.B || r.R-r.L != scale(d, cardWidth) || r.B-r.T != scale(d, cardHeight) {
			t.Fatal(tc, r)
		}
		gap := scale(d, 10)
		if p.Y > w.B && r.B != w.B-gap || p.Y < w.T && r.T != w.T+gap || p.X < w.L && r.L != w.L+gap || p.X > w.R && r.R != w.R-gap {
			t.Fatal("wrong taskbar edge", tc, r)
		}
	}
	if gainAt(0) != 0 || gainAt(176) != 1 || gainAt(178) != 1 || gainAt(299) != 2 {
		t.Fatal("slider range or midpoint")
	}
}

func TestFlyoutActions(t *testing.T) {
	connected := bridge.State{Status: bridge.Connected, ConsoleID: "test"}
	for _, tc := range []struct {
		x, y int
		want action
	}{
		{100, 36, header}, {36, 36, guideButton}, {290, 25, reconnect}, {332, 36, quit}, {35, 107, mute}, {178, 108, slider}, {315, 160, microphone},
		{315, 228, keyboardMouse}, {110, 239, keyboardMouse}, {250, 219, recordHotkey},
		{40, 287, devices}, {190, 287, devices}, {230, 287, devices}, {250, 287, devices},
		{320, 287, more}, {250, 262, nothing}, {190, 307, nothing},
	} {
		if got := flyoutHit(tc.x, tc.y, connected); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	if iconFor(bridge.State{Status: bridge.Connected, KBMActive: true, MicActive: true}) != live+inputOffset {
		t.Fatal("missing indicator")
	}
}

func exampleConsole() bridge.State {
	enabled := true
	return bridge.State{
		Console: "客厅 Xbox", ConsoleID: "test", Volume: .35, KBMHotkey: "Ctrl+Alt+X", OutputName: "Speakers (USB Audio)",
		Status: bridge.Connected, StatusChecked: time.Date(2025, 1, 1, 12, 34, 56, 0, time.UTC),
		ConsoleStatus: xal.ConsoleStatus{Power: "On", Free: 257 * gib / 2, Total: 512 * gib, Remote: &enabled, Streaming: &enabled, Playback: "Stopped"},
		NetworkRTT:    3200 * time.Microsecond, AudioPackets: 5000,
	}
}

func TestFlyoutPower(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var c canvas
	defer c.close()
	s := exampleConsole()
	for _, tc := range []struct {
		status       bridge.Status
		guide, retry action
	}{
		{bridge.Connected, guideButton, reconnect},
		{bridge.Suspending, nothing, nothing},
		{bridge.Paused, wakeConsole, nothing},
		{bridge.Waking, nothing, nothing},
		{bridge.PowerFailed, wakeConsole, reconnect},
		{bridge.Error, wakeConsole, reconnect},
		{bridge.Connecting, nothing, reconnect},
	} {
		s.Status = tc.status
		for x, want := range map[int]action{12: tc.guide, 36: tc.guide, 60: tc.guide, 62: header, 150: header, 284: tc.retry, 306: header, 332: quit} {
			if got := flyoutHit(x, 36, s); got != want {
				t.Fatalf("%s x=%d: got %v, want %v", tc.status, x, got, want)
			}
		}
		for _, dpi := range []int32{96, 120, 144, 192} {
			if !c.prepare(dpi) {
				t.Fatal("DIB creation failed")
			}
			light := guideLight{status: guideState(s), reducedMotion: true}
			level, _ := light.intensity(time.Now())
			frame := guideFrame{level: level, fault: light.status == bridge.Error}
			c.draw(s, nothing, false, recorder{}, frame, false)
			flush.Call()
			if prefix := os.Getenv("XBOX_TEST_POWER_PREVIEW"); prefix != "" && dpi == 192 {
				if s.Status == bridge.Connected {
					preview(t, &c, prefix+"-on.png")
					c.draw(s, nothing, false, recorder{}, frame, true)
					flush.Call()
					preview(t, &c, prefix+"-details.png")
					frame.progress = .68
					c.draw(s, guideButton, false, recorder{}, frame, false)
					flush.Call()
					preview(t, &c, prefix+"-hold.png")
				} else if s.Status == bridge.Paused {
					preview(t, &c, prefix+"-off.png")
				} else if s.Status == bridge.Error {
					preview(t, &c, prefix+"-error.png")
				} else if s.Status == bridge.Connecting {
					preview(t, &c, prefix+"-connecting.png")
				}
			}
		}
	}
	s.ConsoleID = ""
	for _, status := range []bridge.Status{bridge.Connected, bridge.Paused, bridge.Disconnected} {
		s.Status = status
		if a := flyoutHit(36, 36, s); a == wakeConsole || a == sleepConsole {
			t.Fatalf("power enabled without console ID for %s", status)
		}
	}
}

func TestFlyoutRecord(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b := bridge.New(bridge.Options{Tray: true})
	defer b.Stop()
	w := &window{ctrl: b, dpi: 96}
	if err := w.create(); err != nil {
		t.Fatal(err)
	}
	defer w.destroy()
	// Exercise the real window procedure without showing or focusing it.
	w.visible = true
	send := func(id, wp, lp uintptr) { sendMessage.Call(w.hwnd, id, wp, lp) }
	for _, event := range []uintptr{wmLeave, wmCaptureChanged, wmKey, wmMoveMouse} {
		w.pressed = guideButton
		w.hold = guideHold{start: time.Now(), id: "example"}
		send(event, 27, 150|36<<16)
		if w.pressed != nothing || !w.hold.start.IsZero() || !w.visible {
			t.Fatalf("guide hold was not cancelled on message %x", event)
		}
	}
	w.animateGuide(true)
	if !w.guide.timer {
		t.Fatal("guide timer did not start")
	}
	send(wmTimer, guideTimer, 0)
	w.details = true
	send(wmLeftDown, 0, 315|160<<16)
	send(wmWheel, 120<<16, 0)
	send(wmKey, 27, 0)
	if w.details || !w.visible || b.MicEnabled() || b.Volume() != 1 {
		t.Fatal("details page should block hidden controls and return on Escape")
	}
	start := func() {
		send(wmLeftDown, 0, 250|219<<16)
		send(wmLeftUp, 0, 250|219<<16)
		if !w.record.active {
			t.Fatal("not recording")
		}
	}
	start()
	send(wmKey, 'M', 0)
	if !w.record.active || w.record.problem == "" || b.Muted() {
		t.Fatal(w.record)
	}
	send(wmKey, 27, 0)
	if w.record.active || !w.visible || b.KBMHotkey() != "Ctrl+Alt+X" {
		t.Fatal("cancel")
	}
	start()
	send(wmSysKey, 18, 0)
	send(wmSysKey, 'Z', 0)
	if w.record.active || b.KBMHotkey() != "Alt+Z" {
		t.Fatal(b.State())
	}
	start()
	send(wmKey, 17, 1<<24)
	send(wmKeyUp, 17, 1<<24)
	if w.record.active || b.KBMHotkey() != "RightCtrl" {
		t.Fatal(b.State())
	}
	start()
	send(wmKey, 119, 0)
	reload := bridge.New(bridge.Options{})
	defer reload.Stop()
	if w.record.active || reload.KBMHotkey() != "F8" {
		t.Fatal(reload.State())
	}
	send(wmLeftDown, 0, 315|230<<16)
	send(wmLeftUp, 0, 36|36<<16)
	if !w.visible || w.pressed != nothing || b.KBMEnabled() {
		t.Fatal("dragging from the keyboard toggle onto the power button should cancel the click")
	}
	send(wmLeftDown, 0, 315|230<<16)
	if !w.visible {
		t.Fatal("early capture")
	}
	send(wmLeftUp, 0, 315|230<<16)
	if w.visible || w.guide.timer || b.KBMEnabled() || b.State().KBMError == "" {
		t.Fatal(b.State())
	}
}

func handles() (uintptr, uintptr) {
	get := user.NewProc("GetGuiResources")
	g, _, _ := get.Call(uintptr(windows.CurrentProcess()), 0)
	u, _, _ := get.Call(uintptr(windows.CurrentProcess()), 1)
	return g, u
}
func TestXboxIcon(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if unsafe.Sizeof(uintptr(0)) == 8 && (unsafe.Sizeof(iconData{}) != 976 || unsafe.Sizeof(windowClass{}) != 80 || unsafe.Sizeof(msg{}) != 48) {
		t.Fatal("Win64 ABI mismatch", unsafe.Sizeof(iconData{}))
	}
	for pass := range 3 {
		beforeG, beforeU := handles()
		for _, size := range []int{16, 32} {
			for v := normal; v < iconCount; v++ {
				h, err := makeIcon(size, v)
				if err != nil || h == 0 {
					t.Fatal(err)
				}
				var info struct {
					Icon, X, Y  uint32
					Mask, Color uintptr
				}
				ok, _, _ := user.NewProc("GetIconInfo").Call(h, uintptr(unsafe.Pointer(&info)))
				if ok == 0 || info.Icon != 1 || info.Color == 0 || info.Mask == 0 {
					t.Error("invalid icon", v)
				}
				var bitmap struct {
					Kind, Width, Height, Stride int32
					Planes, Bits                uint16
					Data                        uintptr
				}
				gdi.NewProc("GetObjectW").Call(info.Color, unsafe.Sizeof(bitmap), uintptr(unsafe.Pointer(&bitmap)))
				if int(bitmap.Width) != size || int(bitmap.Height) != size || bitmap.Bits != 32 {
					t.Error("invalid ARGB bitmap", bitmap)
				}
				deleteObject.Call(info.Mask)
				deleteObject.Call(info.Color)
				if ok, _, _ := destroyIcon.Call(h); ok == 0 {
					t.Error("DestroyIcon failed")
				}
			}
		}
		if g, u := handles(); pass > 0 && (g != beforeG || u != beforeU) {
			t.Fatalf("resource leak GDI %d -> %d, USER %d -> %d", beforeG, g, beforeU, u)
		}
	}
}

func TestShellIcon(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	if os.Getenv("XBOX_TEST_SHELL") != "1" {
		t.Skip("set XBOX_TEST_SHELL=1 to test a temporary notification icon")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	guard, err := windows.CreateMutex(nil, false, wide(`Local\XboxAudioBridgeTray`))
	if guard != 0 {
		defer windows.CloseHandle(guard)
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		t.Skip("tray already running")
	}
	if err != nil {
		t.Fatal(err)
	}
	b := bridge.New(bridge.Options{Volume: 1})
	defer b.Stop()
	w := &window{ctrl: b, dpi: 96}
	if err := w.create(); err != nil {
		t.Fatal(err)
	}
	defer w.destroy()
	if err := w.refresh(nimAdd); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := w.notify(nimDelete, 0, 0, "", ""); err != nil {
			t.Error(err)
		}
	}()
	b.SetMuted(true)
	if err := w.refresh(nimModify); err != nil {
		t.Fatal(err)
	}
	w.position()
	t.Log("anchor", w.anchor(), "dpi", w.dpi)
	// The second instance must post wmShow to the existing window and exit.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Run(ctx, bridge.Options{}); err != nil {
		t.Fatal(err)
	}
	var m msg
	if ok, _, _ := user.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&m)), w.hwnd, wmShow, wmShow, 1); ok == 0 || m.ID != wmShow {
		t.Fatal("no notification from second instance")
	}
}

func TestFlyoutWindow(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	b := bridge.New(bridge.Options{Volume: 1, Console: "Living Room"})
	defer b.Stop()
	for pass := range 3 {
		g, u := handles()
		w := &window{ctrl: b, dpi: 96}
		if err := w.create(); err != nil {
			t.Fatal(err)
		}
		menu, _, _ := createMenu.Call()
		items := make(map[uintptr]choice)
		w.submenu(menu, items, false)
		w.submenu(menu, items, true)
		w.inputMenu(menu)
		if len(items) < 2 {
			t.Error("missing device menus")
		}
		destroyMenu.Call(menu)
		// Deliver actual Win32 messages to the hidden window.
		send := user.NewProc("SendMessageW")
		send.Call(w.hwnd, wmWheel, 120<<16, 0)
		if b.Volume() < 1.049 || b.Volume() > 1.051 {
			t.Error("wheel gain", b.Volume())
		}
		send.Call(w.hwnd, wmLeftDown, 0, sliderLeft|107<<16)
		send.Call(w.hwnd, wmMoveMouse, 1, sliderRight|107<<16)
		if b.Volume() != 2 {
			t.Error("slider drag", b.Volume())
		}
		send.Call(w.hwnd, wmLeftUp, 0, 177|107<<16)
		if b.Volume() != 1 || w.drag {
			t.Error("slider release", b.Volume(), w.drag)
		}
		if flyoutHit(120, 30, b.State()) != header {
			t.Fatal("header hit target")
		}
		// Left-button-down on the tray icon must not steal focus from Explorer
		// so Windows 11 lets the user drag the icon out of the overflow tray.
		send.Call(w.hwnd, wmTray, 1, wmLeftDown)
		if w.visible {
			t.Fatal("wmLeftDown on tray should not open flyout before button up")
		}
		w.mouse(wmLeftDown, 35, 105)
		if !b.Muted() {
			t.Fatal("mute hit target")
		}
		// Dragging the slider above 0% should auto-unmute.
		send.Call(w.hwnd, wmLeftDown, 0, 177|107<<16)
		send.Call(w.hwnd, wmLeftUp, 0, 177|107<<16)
		if b.Muted() {
			t.Fatal("slider drag should unmute")
		}
		w.mouse(wmLeftDown, 315, 168)
		if !b.MicEnabled() {
			t.Fatal("mic hit target")
		}
		w.mouse(wmLeftDown, 315, 168)
		for _, dpi := range []int32{96, 120, 144, 192} {
			if !w.canvas.prepare(dpi) {
				t.Fatal("DIB creation failed")
			}
			s := b.State()
			s.Status, s.ConsoleID, s.OutputName = bridge.Connected, "test", "Speaker (Realtek(R) Audio)"
			s.MicActive = pass == 1
			s.MicEnabled = s.MicActive
			s.Muted = pass == 2
			if pass == 2 {
				s.MicError = "无法打开麦克风，请检查设备及隐私权限"
			}
			s.KBMActive = pass == 2
			s.KBMEnabled = s.KBMActive
			w.canvas.draw(s, nothing, false, recorder{active: pass == 0}, guideFrame{level: 1}, false)
			flush.Call()
			if path := os.Getenv("XBOX_TEST_PREVIEW"); path != "" && dpi == 144 && pass == 1 {
				preview(t, &w.canvas, path)
			}
		}
		w.destroy()
		if gg, uu := handles(); pass > 0 && (gg != g || uu != u) {
			t.Fatalf("GDI %d -> %d, USER %d -> %d", g, gg, u, uu)
		} else if pass > 0 {
			t.Logf("GDI delta %d, USER delta %d", gg-g, uu-u)
		}
	}
}

func TestShellMessagePump(t *testing.T) {
	if os.Getenv("XBOX_TEST_SHELL") != "1" {
		t.Skip("set XBOX_TEST_SHELL=1 to test the Win32 message loop")
	}
	// Do not open a remote session, or activate an existing user instance.
	guard, err := windows.CreateMutex(nil, false, wide(`Local\XboxAudioBridgeTray`))
	if guard != 0 {
		windows.CloseHandle(guard)
	}
	if err == windows.ERROR_ALREADY_EXISTS {
		t.Skip("tray already running")
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := Run(ctx, bridge.Options{}); err != nil {
		t.Fatal(err)
	}
	if active != nil {
		t.Fatal("window not released")
	}
}

func TestHUDLatency(t *testing.T) {
	for _, tc := range []struct {
		rtt  time.Duration
		want string
	}{
		{0, "-- ms"},
		{50 * time.Microsecond, "<0.1 ms"},
		{850 * time.Microsecond, "0.9 ms"},
		{3200 * time.Microsecond, "3.2 ms"},
		{46700 * time.Microsecond, "47 ms"},
	} {
		if got := latencyText(tc.rtt); got != tc.want {
			t.Fatalf("latencyText(%s) = %q, want %q", tc.rtt, got, tc.want)
		}
	}
}

func TestHUDWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("APPDATA", t.TempDir())
	b := bridge.New(bridge.Options{Volume: 1, Console: "Living Room"})
	defer b.Stop()
	if !b.KBMHUD() {
		t.Fatal("HUD should default to enabled")
	}
	w := &window{ctrl: b, dpi: 96}
	if err := w.create(); err != nil {
		t.Fatal(err)
	}
	defer w.destroy()
	fg := user.NewProc("GetForegroundWindow")
	beforeFG, _, _ := fg.Call()

	s := b.State()
	s.KBMActive = true
	s.MicEnabled = true
	s.MicActive = true
	s.NetworkRTT = 3200 * time.Microsecond
	w.hud.sync(s, false)
	if !w.hud.visible || w.hud.width != hudNativeWidth {
		t.Fatalf("expected native HUD visible, got visible=%v width=%d", w.hud.visible, w.hud.width)
	}
	w.hud.dpi = 144
	w.hud.draw(s)
	flush.Call()
	if path := os.Getenv("XBOX_TEST_HUD_PREVIEW"); path != "" {
		preview(t, &w.hud.canvas, path)
	}
	afterFG, _, _ := fg.Call()
	if afterFG == w.hud.hwnd && beforeFG != w.hud.hwnd {
		t.Fatal("HUD must not steal foreground focus")
	}

	s.NetworkRTT = 18 * time.Millisecond
	w.hud.sync(s, false)
	if w.hud.last.latency != "18 ms" {
		t.Fatal("latency change missed", w.hud.last)
	}
	// Volume & mute updates must update HUD snapshot cleanly.
	s.Volume = 0.75
	s.Muted = true
	w.hud.sync(s, false)
	if !w.hud.last.muted || w.hud.last.volPct != 75 {
		t.Fatalf("expected updated HUD audio snapshot, got %+v", w.hud.last)
	}

	// Switch to gamepad mode and verify expanded HUD.
	s.KBMMode = "gamepad"
	w.hud.sync(s, false)
	if !w.hud.visible || w.hud.height != hudGamepadHeight {
		t.Fatalf("expected gamepad HUD visible, got visible=%v height=%d", w.hud.visible, w.hud.height)
	}

	// Disable HUD preference and verify it hides immediately.
	if err := b.SetKBMHUD(false); err != nil {
		t.Fatal(err)
	}
	s.KBMHUD = b.KBMHUD()
	w.hud.sync(s, false)
	if w.hud.visible {
		t.Fatal("HUD should hide when disabled")
	}
}

// Optional offscreen snapshot of our test DIB, never the user's desktop.
func preview(t *testing.T, c *canvas, path string) {
	im := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
	for i, p := range c.pixels {
		im.SetRGBA(i%c.width, i/c.width, color.RGBA{uint8(p >> 16), uint8(p >> 8), uint8(p), 255})
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, im); err != nil {
		t.Fatal(err)
	}
}
