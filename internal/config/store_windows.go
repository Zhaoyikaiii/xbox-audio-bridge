package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Store struct{ Path string }

func Default() (Store, error) {
	dir, err := appConfigDir()
	if err != nil {
		return Store{}, err
	}
	return Store{filepath.Join(dir, "tokens.json")}, nil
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
