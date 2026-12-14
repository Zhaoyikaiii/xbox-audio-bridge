// Package config stores the minimum credentials needed to renew a session.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Tokens struct {
	AuthMode    string // "msal" (Greenlight v3 device code) or "xal" (legacy SISU)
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

type Store struct{ Path string }

func Default() (Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Store{}, err
	}
	return Store{filepath.Join(dir, "xbox-audio-bridge", "tokens.json")}, nil
}

type envelope struct{ DPAPI []byte }

// Use the current user's DPAPI scope, including for the device key.
func protect(src []byte, encrypt bool) ([]byte, error) {
	if len(src) == 0 {
		return nil, errors.New("empty credential data")
	}
	in := windows.DataBlob{Size: uint32(len(src)), Data: &src[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, fmt.Errorf("DPAPI: %w", err)
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	data := unsafe.Slice(out.Data, out.Size)
	defer clear(data)
	return bytes.Clone(data), nil
}

func (s Store) Load() (Tokens, error) {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		return Tokens{}, err
	}
	var e envelope
	if err = json.Unmarshal(b, &e); err != nil {
		return Tokens{}, err
	}
	plain, err := protect(e.DPAPI, false)
	if err != nil {
		return Tokens{}, err
	}
	defer clear(plain)
	var t Tokens
	err = json.Unmarshal(plain, &t)
	return t, err
}

func (s Store) Save(t Tokens) error {
	plain, err := json.Marshal(t)
	if err != nil {
		return err
	}
	defer clear(plain)
	data, err := protect(plain, true)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(envelope{data})
	if err != nil {
		return err
	}
	return writeFile(s.Path, raw)
}

func writeFile(path string, raw []byte) error {
	dir := filepath.Dir(path)
	var err error
	if err = os.MkdirAll(dir, 0700); err != nil {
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
