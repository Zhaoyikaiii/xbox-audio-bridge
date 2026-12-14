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
