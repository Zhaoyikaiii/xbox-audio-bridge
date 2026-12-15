package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	t.Setenv("HOME", dir)
	if s, err := LoadSettings(); err != nil || s != (Settings{ToggleHotkey: "Ctrl+Alt+X", MouseSensitivity: 1, KBMMode: KBMModeNative, XboxKeyMap: "auto", Volume: 1}) {
		t.Fatal(s, err)
	}
	for input, want := range map[float64]float64{.01: .2, 1.5: 1.5, 10: 3} {
		if err := SaveSettings(Settings{ToggleHotkey: "Alt+Z", MouseSensitivity: input, KBMMode: KBMModeGamepad, HideKBMHUD: true}); err != nil {
			t.Fatal(err)
		}
		if s, err := LoadSettings(); err != nil || s != (Settings{ToggleHotkey: "Alt+Z", MouseSensitivity: want, KBMMode: KBMModeGamepad, HideKBMHUD: true, XboxKeyMap: "auto"}) {
			t.Fatal(s, err)
		}
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configDir, "xbox-audio-bridge", "settings.json")
	if err := os.WriteFile(path, []byte(`{"ToggleHotkey":"F8"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if s, err := LoadSettings(); err != nil || s != (Settings{ToggleHotkey: "F8", MouseSensitivity: 1, KBMMode: KBMModeNative, XboxKeyMap: "auto", Volume: 1}) {
		t.Fatal(s, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "tokens.json")); !os.IsNotExist(err) {
		t.Fatal("tokens touched")
	}
}
