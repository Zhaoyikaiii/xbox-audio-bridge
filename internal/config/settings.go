package config

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	DefaultHotkey  = "Ctrl+Alt+X"
	KBMModeNative  = "native"
	KBMModeGamepad = "gamepad"
	DefaultKBMMode = KBMModeNative
)

type Settings struct {
	ToggleHotkey     string
	VolumeUpHotkey   string
	VolumeDownHotkey string
	MuteHotkey       string
	MicHotkey        string
	MouseSensitivity float64
	KBMMode          string
	HideKBMHUD       bool
	XboxKeyMap       string
	Volume           float64
	Muted            bool
	MicEnabled       bool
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
	s.Volume = max(0, min(2, s.Volume))
	if s.XboxKeyMap == "" {
		s.XboxKeyMap = "auto"
	}
	return s
}

func settingsPath() (string, error) {
	dir, err := appConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

// Windows can deny the atomic rename while a reader has settings.json open.
// Keep in-process readers and writers under the same lock.
var settingsMu sync.Mutex

func LoadSettings() (Settings, error) {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return loadSettings()
}

func loadSettings() (Settings, error) {
	// Unmarshal over defaults so a saved zero volume survives a restart.
	defaults := Settings{ToggleHotkey: DefaultHotkey, MouseSensitivity: 1, KBMMode: DefaultKBMMode, XboxKeyMap: "auto", Volume: 1}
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

// UpdateSettings serializes the audio autosave and individual key binding
// changes. Never replace unreadable settings with defaults on a timer.
func UpdateSettings(change func(*Settings)) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	s, err := loadSettings()
	if err != nil {
		return err
	}
	change(&s)
	return saveSettings(s)
}

func SaveSettings(s Settings) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	return saveSettings(s)
}

func saveSettings(s Settings) error {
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
