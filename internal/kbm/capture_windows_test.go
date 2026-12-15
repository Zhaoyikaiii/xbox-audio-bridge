package kbm

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"

	"xbox-audio-bridge/internal/rtc"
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
	name, _ := windows.UTF16PtrFromString("XboxAudioBridgeTest-" + uuid.NewString())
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
	s := inputState{hotkey: h}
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
		s = inputState{hotkey: h}
		s.key(ctrl, true)
		s.key(0xa1, true)
		if s.key(27, true) || !s.exiting || s.key('A', true) {
			t.Fatal("emergency escape")
		}
	}
	s = inputState{hotkey: Hotkey{VK: RightCtrl}}
	if !s.key(RightCtrl, true) || !s.exiting || !s.key(RightCtrl, false) {
		t.Fatal("RightCtrl")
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
		if err = c.SetHotkey(h); err != nil {
			t.Fatal(err)
		}
		if err = c.call(func() error {
			if c.mouse != 0 || c.keyboard != 0 || c.stopTicks != nil {
				t.Error("active while off")
			}
			postMessage.Call(c.hwnd, 0x312, c.hotkeyID, uintptr(h.VK<<16|h.Modifiers))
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
		if err = c.SetHotkey(Hotkey{}); err != nil {
			t.Fatal(err)
		}
		c.Close()
		if c.frames != nil || c.input.mapper.Step() != (rtc.GamepadState{}) {
			t.Fatal("stuck state")
		}
	}
}

func TestInCaptureAudioMicControlsAndMediaKeys(t *testing.T) {
	s := inputState{hotkey: Hotkey{Modifiers: Ctrl | Alt, VK: 'X'}, useNative: true, mapper: *NewMapper(1), native: *NewNativeTracker(1)}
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
