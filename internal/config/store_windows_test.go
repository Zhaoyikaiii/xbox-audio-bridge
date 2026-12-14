package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDPAPIStoreAndExpiry(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "config", "tokens.json")}
	now := time.Unix(1700000000, 0)
	tok := Tokens{Key: bytes.Repeat([]byte{0xf3}, 32), Refresh: "secret-refresh", GS: "secret-gs", BaseURI: "https://region.test", Expires: now.Add(61 * time.Second)}
	if err := s.Save(tok); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(s.Path)
	if err != nil || bytes.Contains(b, []byte("secret-")) || bytes.Contains(b, []byte("Refresh")) {
		t.Fatal("unexpected plaintext or file read failure", err)
	}
	got, err := s.Load()
	if err != nil || !bytes.Equal(tok.Key, got.Key) || tok.Refresh != got.Refresh || !got.Valid(now) || got.Valid(now.Add(time.Second)) {
		t.Fatal("credentials or 60s margin", err)
	}
	got.LastConsole = "new"
	if err = s.Save(got); err != nil {
		t.Fatal(err)
	}
	got, err = s.Load()
	if err != nil || got.LastConsole != "new" {
		t.Fatal("replacement failed", err)
	}
	b[len(b)/2] ^= 1
	if err = os.WriteFile(s.Path, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Load(); err == nil {
		t.Fatal("accepted corrupt token file")
	}
}
