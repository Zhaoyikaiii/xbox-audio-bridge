// Package config stores the minimum credentials needed to renew a session.
package config

import (
	"os"
	"path/filepath"
	"time"
)

type Tokens struct {
	AuthMode    string // "msal" (device code) or "xal" (legacy SISU).
	Key         []byte // Raw P-256 private scalar for XAL mode.
	Refresh     string
	GS          string
	BaseURI     string
	Expires     time.Time
	LastConsole string
}

func (t Tokens) Valid(now time.Time) bool {
	return t.GS != "" && t.BaseURI != "" && now.Add(time.Minute).Before(t.Expires)
}

func appConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	// Keep the existing storage path for settings and Windows credentials.
	return filepath.Join(dir, "xbox-audio-bridge"), nil
}

func writeFile(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
