package kbm

import (
	"testing"

	"xbox-audio-bridge/internal/rtc"
)

func TestNativeTrackerKeysAndModifiers(t *testing.T) {
	n := NewNativeTracker(1)
	if ev, ok := n.Key(0xa0, true); !ok || !ev.Pressed || ev.KeyCode != 0x10 {
		t.Fatalf("LShift down: %+v %v", ev, ok)
	}
	// Repeat down should be deduplicated.
	if _, ok := n.Key(0xa0, true); ok {
		t.Fatal("duplicate down should be ignored")
	}
	// Pressing RShift while LShift is held keeps Shift down without duplicate event.
	if _, ok := n.Key(0xa1, true); ok {
		t.Fatal("RShift while LShift held should not emit duplicate")
	}
	// Releasing LShift while RShift is still held keeps Shift down.
	if _, ok := n.Key(0xa0, false); ok {
		t.Fatal("releasing LShift while RShift held should not release Shift")
	}
	// Releasing RShift releases Shift.
	if ev, ok := n.Key(0xa1, false); !ok || ev.Pressed || ev.KeyCode != 0x10 {
		t.Fatalf("RShift up: %+v %v", ev, ok)
	}
	if ev, ok := n.Key('W', true); !ok || !ev.Pressed || ev.KeyCode != 'W' {
		t.Fatalf("W down: %+v %v", ev, ok)
	}
	var released []Event
	n.ReleaseAll(func(e Event) { released = append(released, e) })
	if len(released) != 1 || released[0].Kind != EventKey || released[0].Key.Pressed || released[0].Key.KeyCode != 'W' {
		t.Fatalf("unexpected release events: %+v", released)
	}
}

func TestNativeTrackerMouseAndRelease(t *testing.T) {
	n := NewNativeTracker(1)
	n.Move(5, -3)
	st, ok := n.FlushMouse()
	if !ok || st.X != 10 || st.Y != -6 || st.Buttons != 0 || st.Relative != 0 {
		t.Fatalf("flush move: %+v %v", st, ok)
	}
	if _, ok := n.FlushMouse(); ok {
		t.Fatal("second flush should be empty")
	}
	st, ok = n.MouseButton(MouseLeft, true)
	if !ok || st.Buttons != rtc.MouseButtonLeft {
		t.Fatalf("left down: %+v %v", st, ok)
	}
	n.Wheel(0, 120)
	st, ok = n.FlushMouse()
	if !ok || st.WheelY != 120 || st.Buttons != rtc.MouseButtonLeft {
		t.Fatalf("wheel: %+v %v", st, ok)
	}
	var released []Event
	n.ReleaseAll(func(e Event) { released = append(released, e) })
	if len(released) != 1 || released[0].Kind != EventMouse || released[0].Mouse.Buttons != 0 {
		t.Fatalf("mouse release: %+v", released)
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
