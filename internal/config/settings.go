package config

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	DefaultHotkey  = "Ctrl+Alt+X"
	KBMModeNative  = "native"
	KBMModeGamepad = "gamepad"
	DefaultKBMMode = KBMModeNative
)

type Settings struct {
	ToggleHotkey     string
	MouseSensitivity float64
	KBMMode          string
	HideKBMHUD       bool
}

func NormalizeKBMMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case KBMModeGamepad:
		return KBMModeGamepad
	default:
		return KBMModeNative
	}
}

func ClampSensitivity(v float64) float64 {
	if math.IsNaN(v) {
		return 1
	}
	return max(.2, min(3, v))
}

func (s Settings) normalized() Settings {
	if s.ToggleHotkey == "" {
		s.ToggleHotkey = DefaultHotkey
	}
	s.MouseSensitivity = ClampSensitivity(s.MouseSensitivity)
	s.KBMMode = NormalizeKBMMode(s.KBMMode)
	return s
}

func settingsPath() (string, error) {
	store, err := Default()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(store.Path), "settings.json"), nil
}

func LoadSettings() (Settings, error) {
	defaults := Settings{ToggleHotkey: DefaultHotkey, MouseSensitivity: 1, KBMMode: DefaultKBMMode, HideKBMHUD: false}
	path, err := settingsPath()
	if err != nil {
		return defaults, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	s := defaults
	if err = json.Unmarshal(data, &s); err != nil {
		return defaults, err
	}
	return s.normalized(), nil
}

func SaveSettings(s Settings) error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.normalized(), "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'))
}
