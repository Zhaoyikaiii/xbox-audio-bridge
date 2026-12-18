package kbm

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"

	"xboxpipe/internal/config"
	"xboxpipe/internal/rtc"
)

// Exercise the real install/teardown path on a fresh, non-interactive
// desktop. Never call SwitchDesktop or synthesize system input.
func TestIsolatedHookLifecycle(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	threadDesktop := user.NewProc("GetThreadDesktop")
	setDesktop := user.NewProc("SetThreadDesktop")
	tid := uintptr(windows.GetCurrentThreadId())
	old, _, err := threadDesktop.Call(tid)
	if old == 0 {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString("XboxPipeTest-" + uuid.NewString())
	desktop, _, err := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	if desktop == 0 {
		t.Fatal(err)
	}
	defer user.NewProc("CloseDesktop").Call(desktop)
	if ok, _, err := setDesktop.Call(desktop); ok == 0 {
		t.Fatal(err)
	}
	defer func() {
		if ok, _, err := setDesktop.Call(old); ok == 0 {
			t.Error(err)
		}
	}()
	if current, _, _ := threadDesktop.Call(tid); current != desktop || current == old {
		t.Fatal("desktop isolation failed")
	}
	var module windows.Handle
	if err := windows.GetModuleHandleEx(2, nil, &module); err != nil {
		t.Fatal(err)
	}
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, uintptr(module), 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	defer destroyWindow.Call(hwnd)
	c := &Capture{hwnd: hwnd, instance: uintptr(module)}
	for range 3 {
		if err := c.install(); err != nil {
			t.Fatal(err)
		}
		keyboard, mouse := c.keyboard, c.mouse
		c.release(false)
		if keyboard == 0 || mouse == 0 || c.keyboard != 0 || c.mouse != 0 {
			t.Fatal("hook handles")
		}
		for _, h := range []uintptr{keyboard, mouse} {
			if ok, _, _ := unhook.Call(h); ok != 0 {
				t.Fatal("hook still installed after release")
			}
		}
	}
}

func TestExitAndModifiers(t *testing.T) {
	h, _ := ParseHotkey("Ctrl+Alt+X")
	s := inputState{hotkeys: Hotkeys{ControlToggle: h}}
	s.inherited[LeftCtrl] = true
	s.inherited['X'] = true
	if !s.key('X', true) || s.exiting || !s.key('X', false) || s.key(LeftCtrl, false) {
		t.Fatal("entry chord")
	}
	for _, v := range []uint32{LeftCtrl, 0xa4, LeftShift, 'X'} {
		if !s.key(v, true) {
			t.Fatal("key leaked", v)
		}
	}
	if !s.exiting || s.key('A', true) || !s.key('X', true) || !s.key('X', false) || s.key('X', false) || s.drain != 0 {
		t.Fatal("toggle release")
	}
	for _, ctrl := range []uint32{LeftCtrl, RightCtrl} {
		s = inputState{hotkeys: Hotkeys{ControlToggle: h}}
		s.key(ctrl, true)
		s.key(0xa1, true)
		if s.key(27, true) || !s.exiting || s.key('A', true) {
			t.Fatal("emergency escape")
		}
	}
	s = inputState{hotkeys: Hotkeys{ControlToggle: {VK: RightCtrl}}}
	if !s.key(RightCtrl, true) || !s.exiting || !s.key(RightCtrl, false) {
		t.Fatal("RightCtrl")
	}
}

func TestXboxMappingKeepsLocalControls(t *testing.T) {
	mapping, _ := ParseKeyMap("auto", true)
	keys, _ := LoadHotkeys(config.Settings{ToggleHotkey: "Ctrl+Q"})
	s := inputState{mapping: mapping, useNative: true, hotkeys: keys}
	for _, tc := range []struct {
		key  uint32
		code uint8
	}{{CapsLock, 0x11}, {LeftCtrl, CapsLock}, {RightCtrl, 0x11}} {
		for _, down := range []bool{true, false} {
			swallow, ev, ok := s.keyEvent(tc.key, down)
			if !swallow || !ok || ev.Kind != EventKey || ev.Key.KeyCode != tc.code || ev.Key.Pressed != down {
				t.Fatalf("key=%x down=%t event=%+v", tc.key, down, ev)
			}
		}
	}
	// Local controls follow the logical Windows modifier even when it sends
	// Caps Lock to Xbox. The shortcut itself must not be sent to the game.
	s.key(LeftCtrl, true)
	s.key(0xa4, true)
	if _, ev, ok := s.keyEvent('V', true); !ok || ev.Control != ControlMic {
		t.Fatal("lost mic shortcut")
	}
	s.key('V', false)
	s.key(0xa4, false)
	if swallow, _, emitted := s.keyEvent('Q', true); !swallow || emitted || !s.exiting {
		t.Fatal("lost Ctrl+Q")
	}
	s = inputState{mapping: mapping}
	s.key(CapsLock, true)
	if s.mapper.Step().Buttons&rtc.B == 0 {
		t.Fatal("gamepad mapping missed physical left Ctrl")
	}
	s.key(CapsLock, false)
	s.key(LeftCtrl, true)
	s.key(LeftShift, true)
	if s.key(27, true) || !s.exiting {
		t.Fatal("emergency chord must use local Ctrl")
	}
}

func TestXboxMappingSharedDestination(t *testing.T) {
	mapping, _ := ParseKeyMap("ctrl", false)
	s := inputState{mapping: mapping, useNative: true}
	for i, key := range []uint32{LeftCtrl, LeftCtrl, CapsLock, RightCtrl, LeftCtrl, RightCtrl, CapsLock} {
		_, ev, emitted := s.keyEvent(key, i < 4)
		if emitted != (i == 0 || i == 6) || emitted && (ev.Key.KeyCode != 0x11 || ev.Key.Pressed != (i == 0)) {
			t.Fatalf("step %d: %+v", i, ev)
		}
	}
	s.key(CapsLock, true)
	var releases []Event
	s.native.ReleaseAll(func(ev Event) { releases = append(releases, ev) })
	if len(releases) != 1 || releases[0].Key.KeyCode != 0x11 || releases[0].Key.Pressed {
		t.Fatal(releases)
	}
}

func TestSamplingAndBackpressure(t *testing.T) {
	out := make(chan rtc.GamepadState, 2)
	failed := make(chan error, 1)
	c := &Capture{frames: out, change: func(on bool, err error) { failed <- err }}
	c.input.mapper = *NewMapper(1)
	c.sample()
	if len(out) != 0 {
		t.Fatal("idle frame")
	}
	c.input.key('G', true)
	c.sample()
	c.sample()
	if len(out) != 1 || (<-out).Buttons != rtc.RightThumb {
		t.Fatal("unchanged button repeated")
	}
	c.input.key('G', false)
	c.sample()
	if len(out) != 1 || (<-out) != (rtc.GamepadState{}) {
		t.Fatal("release lost")
	}
	c.input.key('W', true)
	c.sample()
	c.sample()
	if len(out) != 2 {
		t.Fatal("held stick not refreshed")
	}
	c.sample()
	select {
	case err := <-failed:
		if err == nil || c.frames != nil || !c.input.exiting {
			t.Fatal("stalled queue did not release")
		}
	case <-time.After(time.Second):
		t.Fatal("release timeout")
	}
}

func TestRawLayoutAndMouseButtons(t *testing.T) {
	if unsafe.Sizeof(rawMouse{}) != 24 || unsafe.Offsetof(rawMouse{}.X) != 12 || unsafe.Sizeof(rawHeader{}) != 8+unsafe.Sizeof(uintptr(0))*2 {
		t.Fatal("raw input ABI")
	}
	for id, key := range map[uintptr]uint32{0x201: MouseLeft, 0x204: MouseRight, 0x207: MouseMiddle, 0x20b: MouseX1} {
		v, down := mouseButton(id, 1<<16)
		if v != key || !down {
			t.Fatal(id, v)
		}
		v, down = mouseButton(id+1, 1<<16)
		if v != key || down {
			t.Fatal(id, v)
		}
	}
	if v, _ := mouseButton(0x20b, 2<<16); v != MouseX2 {
		t.Fatal(v)
	}
}

// Exercise the actual pump and hotkey registration. Never install a global
// hook or inject keyboard/mouse input into the user's desktop in tests.
func TestCapturePump(t *testing.T) {
	for range 2 {
		changes := make(chan bool, 4)
		c, err := Open(func(on bool, err error) { changes <- on })
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		h, _ := ParseHotkey("Ctrl+Shift+F23")
		if err = c.SetHotkey(ControlToggle, h); err != nil {
			t.Fatal(err)
		}
		if err = c.call(func() error {
			if c.mouse != 0 || c.keyboard != 0 || c.stopTicks != nil {
				t.Error("active while off")
			}
			postMessage.Call(c.hwnd, 0x312, c.hotkeyIDs[ControlToggle], uintptr(h.VK<<16|h.Modifiers))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		select {
		case on := <-changes:
			if !on {
				t.Fatal("expected toggle")
			}
		case <-time.After(time.Second):
			t.Fatal("hotkey timeout")
		}
		for _, id := range []uintptr{8, 0x2b1} {
			if err = c.call(func() error {
				c.frames = make(chan rtc.GamepadState, 1)
				c.input.mapper.Key('G', true)
				postMessage.Call(c.hwnd, id, 7, 0)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			select {
			case on := <-changes:
				if on {
					t.Fatal("expected release")
				}
			case <-time.After(time.Second):
				t.Fatal("release timeout")
			}
		}
		if err = c.SetHotkey(ControlToggle, Hotkey{}); err != nil {
			t.Fatal(err)
		}
		c.Close()
		if c.frames != nil || c.input.mapper.Step() != (rtc.GamepadState{}) {
			t.Fatal("stuck state")
		}
	}
}

func TestInCaptureAudioMicControlsAndMediaKeys(t *testing.T) {
	keys, _ := LoadHotkeys(config.Settings{})
	s := inputState{hotkeys: keys, useNative: true, mapper: *NewMapper(1), native: *NewNativeTracker(1)}
	// Hardware laptop volume keys must pass straight through to Windows.
	for _, vk := range []uint32{0xad, 0xae, 0xaf} {
		swallow, _, hasEv := s.keyEvent(vk, true)
		if swallow || hasEv {
			t.Fatalf("hardware volume key %x should pass through", vk)
		}
	}
	// Hold Ctrl + Alt
	s.keyEvent(LeftCtrl, true)
	s.keyEvent(0xa4, true)
	// Ctrl+Alt+Up emits ControlVolUp (and allows repeats)
	swallow, ev, hasEv := s.keyEvent(0x26, true)
	if !swallow || !hasEv || ev.Kind != EventControl || ev.Control != ControlVolUp {
		t.Fatalf("expected ControlVolUp: swallow=%v ev=%+v has=%v", swallow, ev, hasEv)
	}
	swallow, ev, hasEv = s.keyEvent(0x26, true)
	if !swallow || !hasEv || ev.Control != ControlVolUp {
		t.Fatalf("expected repeat ControlVolUp")
	}
	// Keyup of Up is swallowed cleanly and never sent to Xbox.
	swallow, _, hasEv = s.keyEvent(0x26, false)
	if !swallow || hasEv {
		t.Fatalf("expected swallowed keyup with no event")
	}
	// Ctrl+Alt+M emits ControlMute once (deduplicates repeat).
	swallow, ev, hasEv = s.keyEvent('M', true)
	if !swallow || !hasEv || ev.Control != ControlMute {
		t.Fatalf("expected ControlMute")
	}
	swallow, _, hasEv = s.keyEvent('M', true)
	if !swallow || hasEv {
		t.Fatalf("expected mute repeat suppressed")
	}
	s.keyEvent('M', false)
	// Ctrl+Alt+V emits ControlMic.
	swallow, ev, hasEv = s.keyEvent('V', true)
	if !swallow || !hasEv || ev.Control != ControlMic {
		t.Fatalf("expected ControlMic")
	}
}

func TestGlobalAudioHotkeys(t *testing.T) {
	// Register real shortcuts but post messages only to our own hidden
	// window. Do not synthesize keyboard input on the user's desktop.
	c, err := Open(func(bool, error) { t.Error("audio triggered capture") })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	keys, err := LoadHotkeys(config.Settings{
		VolumeUpHotkey: "Ctrl+Shift+F17", VolumeDownHotkey: "Ctrl+Shift+F18",
		MuteHotkey: "Ctrl+Shift+F19", MicHotkey: "Ctrl+Shift+F20",
	})
	if err != nil {
		t.Fatal(err)
	}
	for a := ControlVolUp; a < ControlCount; a++ {
		if err := c.SetHotkey(a, keys[a]); err != nil {
			t.Fatal(err)
		}
	}
	post := func(a ControlAction) {
		h := keys[a]
		postMessage.Call(c.hwnd, 0x312, c.hotkeyIDs[a], uintptr(h.VK<<16|h.Modifiers))
	}
	if err := c.call(func() error {
		for a := ControlVolUp; a < ControlCount; a++ {
			post(a)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for a := ControlVolUp; a < ControlCount; a++ {
		select {
		case got := <-c.Controls():
			if got != a {
				t.Fatalf("got %v, want %v", got, a)
			}
		case <-time.After(time.Second):
			t.Fatal("global shortcut timeout", a)
		}
	}
	if err := c.call(func() error {
		c.events = make(chan Event, 1)
		post(ControlMic)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.call(func() error {
		c.events = nil
		post(ControlMute)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-c.Controls():
		if got != ControlMute {
			t.Fatal("duplicate global shortcut during capture", got)
		}
	case <-time.After(time.Second):
		t.Fatal("did not resume global shortcuts after release")
	}
}

func TestCustomAudioBindingsDuringCapture(t *testing.T) {
	keys, err := LoadHotkeys(config.Settings{ToggleHotkey: "Ctrl+V", MicHotkey: "Ctrl+Alt+V",
		VolumeUpHotkey: "F8", VolumeDownHotkey: "F9", MuteHotkey: "F10"})
	if err != nil {
		t.Fatal(err)
	}
	for _, native := range []bool{false, true} {
		s := inputState{hotkeys: keys, useNative: native}
		for a := ControlVolUp; a <= ControlMute; a++ {
			v := keys[a].VK
			for i := range 2 {
				swallow, ev, ok := s.keyEvent(v, true)
				if !swallow || ok != (i == 0 || a.Repeats()) || ok && (ev.Kind != EventControl || ev.Control != a) {
					t.Fatalf("action=%v repeat=%d event=%+v", a, i, ev)
				}
			}
			if swallow, _, ok := s.keyEvent(v, false); !swallow || ok || s.mapper.held[v] || s.native.rawHeld[v] {
				t.Fatal("audio shortcut leaked to game", a)
			}
		}
		s.key(LeftCtrl, true)
		s.key(0xa4, true)
		if _, ev, ok := s.keyEvent('V', true); !ok || ev.Control != ControlMic || s.exiting {
			t.Fatal("exact binding did not win over toggle")
		}
		s.key('V', false)
		if _, ev, ok := s.keyEvent('M', true); ok && ev.Kind == EventControl || !s.mapper.held['M'] {
			t.Fatal("old binding still active")
		}
		s.key(0xa4, false)
		s.key('V', true)
		if !s.exiting {
			t.Fatal("toggle no longer works")
		}
	}
}
