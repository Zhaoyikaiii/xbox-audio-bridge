package tray

import (
	"testing"
	"time"

	"xboxpipe/internal/bridge"
)

func TestGuideTransitions(t *testing.T) {
	var g guideLight
	now := time.Now()
	if v, active := g.intensity(now); v != 0 || active {
		t.Fatal("idle guide should be off")
	}
	g.change(bridge.Waking, now)
	if v, active := g.intensity(now.Add(time.Second)); v != 0 || active {
		t.Fatal("guide should stay dim until the connection is ready")
	}
	now = now.Add(time.Second)
	g.change(bridge.Connected, now)
	if v, active := g.intensity(now); !active || v != 0 {
		t.Fatal("transition jumped in brightness")
	}
	now = now.Add(time.Second)
	g.change(bridge.Connected, now)
	if v, active := g.intensity(now); v != 1 || active {
		t.Fatal("connected light should settle and stop")
	}
	g.change(bridge.Suspending, now)
	if v, active := g.intensity(now.Add(300 * time.Millisecond)); !active || v >= 1 || v <= 0 {
		t.Fatal("missing fade out")
	}
	g.change(bridge.Paused, now.Add(time.Second))
	if v, active := g.intensity(now.Add(2 * time.Second)); v != 0 || active {
		t.Fatal("sleep did not extinguish guide")
	}
	g.reducedMotion = true
	for _, s := range []bridge.Status{bridge.Waking, bridge.Connecting, bridge.Reconnecting, bridge.Connected, bridge.Suspending, bridge.Error} {
		g.change(s, now)
		v, active := g.intensity(now)
		later, _ := g.intensity(now.Add(700 * time.Millisecond))
		if active || v != later {
			t.Fatal("animated with motion disabled", s)
		}
	}
}

func TestGuideGesture(t *testing.T) {
	s := exampleConsole()
	now := time.Now()
	h := guideHold{start: now, id: s.ConsoleID}
	for _, tc := range []struct {
		elapsed  time.Duration
		released bool
		want     action
	}{
		{100 * time.Millisecond, false, nothing},
		{100 * time.Millisecond, true, toggleDetails},
		{sleepHold / 2, true, nothing},
		{sleepHold - time.Millisecond, false, nothing},
		{sleepHold - time.Millisecond, true, nothing},
		{sleepHold, false, sleepConsole},
		{sleepHold, true, sleepConsole},
	} {
		if got := h.action(s, now.Add(tc.elapsed), tc.released); got != tc.want {
			t.Fatal(tc, got)
		}
	}
	if h.progress(now.Add(sleepHold/2)) != .5 || h.progress(now.Add(2*sleepHold)) != 1 {
		t.Fatal("progress does not track the hold")
	}
	for _, state := range []bridge.State{
		{Status: bridge.Paused, ConsoleID: s.ConsoleID},
		{Status: bridge.Connected, ConsoleID: "other"},
		{Status: bridge.Connected},
		{Status: bridge.Reconnecting, ConsoleID: s.ConsoleID},
	} {
		if h.action(state, now.Add(sleepHold), false) != nothing {
			t.Fatal("stale press could power down another session")
		}
	}
	if (guideHold{}).action(s, now, true) != nothing {
		t.Fatal("mouse release repeated a completed command")
	}
}

func TestGuideColors(t *testing.T) {
	s := exampleConsole()
	if guideState(s) != bridge.Connected {
		t.Fatal("connected light missing")
	}
	s.ConsoleStatus.Power = "Off"
	if guideState(s) != bridge.Paused {
		t.Fatal("reported shutdown still lit")
	}
	for _, status := range []bridge.Status{bridge.Error, bridge.PowerFailed} {
		if guideState(bridge.State{Status: status}) != bridge.Error || audioIcon(bridge.State{Status: status}) != faultIcon {
			t.Fatal("missing fault light", status)
		}
	}
	if guideState(bridge.State{Status: bridge.Reconnecting, LastError: "network"}) != bridge.Error {
		t.Fatal("missing retry error light")
	}
}

func TestStatusLabels(t *testing.T) {
	s := exampleConsole()
	if consoleSummary(s) != "已开机 · 128.5 GiB 可用" || featureText(s.ConsoleStatus.Remote) != "已开启" {
		t.Fatal(consoleSummary(s))
	}
	s.ConsoleStatus.Power = ""
	s.ConsoleStatus.Total = 0
	if consoleSummary(s) != "电源未知 · 空间未知" || playbackText("") != "未知" || featureText(nil) != "未知" {
		t.Fatal("unknown fields mistaken for powered off or disabled")
	}
	if (&window{}).flyoutHit(guideX, guideY, bridge.State{Status: bridge.Paused, ConsoleID: "test"}) != wakeConsole {
		t.Fatal("paused guide should wake the console")
	}
}
