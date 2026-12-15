package kbm

import (
	"encoding/hex"
	"testing"
)

func TestCtrlCapsDetection(t *testing.T) {
	raw, _ := hex.DecodeString("0000000000000000030000001d003a003a001d0000000000")
	if !CtrlCapsSwapped(raw) {
		t.Fatal("missed two-way scan code swap")
	}
	for i := range raw {
		if CtrlCapsSwapped(raw[:i]) {
			t.Fatal("accepted truncated map", i)
		}
	}
	raw[19] = 0xe0 // Right Ctrl
	if CtrlCapsSwapped(raw) {
		t.Fatal("right Ctrl must not trigger left Ctrl compensation")
	}
}

func TestKeyMap(t *testing.T) {
	for _, tc := range []struct {
		spec       string
		swapped    bool
		ctrl, caps uint8
	}{
		{"auto", false, 0, 0},
		{"auto", true, CapsLock, LeftCtrl},
		{"windows", true, 0, 0},
		{"swap", false, CapsLock, LeftCtrl},
		{"ctrl", false, 0, LeftCtrl},
		{"CapsLock=LeftCtrl, LeftCtrl=Tab", true, 9, LeftCtrl},
	} {
		m, err := ParseKeyMap(tc.spec, tc.swapped)
		if err != nil || m[LeftCtrl] != tc.ctrl || m[CapsLock] != tc.caps || m[RightCtrl] != 0 {
			t.Fatal(tc, err)
		}
	}
	for _, spec := range []string{"Ctrl+Q", "CapsLock=", "Esc=Unknown", "Ctrl=A,LeftCtrl=B"} {
		if _, err := ParseKeyMap(spec, false); err == nil {
			t.Fatal("accepted invalid map", spec)
		}
	}
}
