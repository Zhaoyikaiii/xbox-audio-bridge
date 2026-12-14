package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestProtocolRegisterRestoreAndDelete(t *testing.T) {
	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		t.Fatal(err)
	}
	scheme := "xbox-audio-bridge-test-" + hex.EncodeToString(rnd[:])
	t.Cleanup(func() {
		_ = deleteKeyTree(registry.CURRENT_USER, protocolKeyPath(scheme))
	})

	dir := t.TempDir()
	backupPath := filepath.Join(dir, "protocol-backup.json")
	exePath := `C:\Test\xbox-audio-bridge.exe`

	// 1. Fresh register & unregister (no prior handler)
	if err := registerProtocol(scheme, exePath, backupPath); err != nil {
		t.Fatalf("registerProtocol: %v", err)
	}
	state, err := readProtocolState(scheme)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Existed || !state.CommandExisted || state.Command != protocolCommand(exePath) {
		t.Fatalf("unexpected registered state: %+v", state)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("unexpected backup file for fresh registration: %v", err)
	}
	restored, err := unregisterProtocol(scheme, backupPath)
	if err != nil || restored {
		t.Fatalf("unregister fresh: restored=%v err=%v", restored, err)
	}
	state, err = readProtocolState(scheme)
	if err != nil || state.Existed {
		t.Fatalf("expected key deleted, got state=%+v err=%v", state, err)
	}

	// 2. Register over existing foreign handler -> backup -> re-register -> restore
	base := protocolKeyPath(scheme)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, base, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	_ = k.SetStringValue("", "URL:Original App")
	_ = k.SetStringValue("URL Protocol", "")
	_ = k.Close()
	ck, _, err := registry.CreateKey(registry.CURRENT_USER, base+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	foreignCmd := `"C:\Other\app.exe" "%1"`
	_ = ck.SetStringValue("", foreignCmd)
	_ = ck.Close()

	if err := registerProtocol(scheme, exePath, backupPath); err != nil {
		t.Fatalf("register over foreign: %v", err)
	}
	if err := registerProtocol(scheme, `C:\Moved\xbox-audio-bridge.exe`, backupPath); err != nil {
		t.Fatalf("re-register: %v", err)
	}
	restored, err = unregisterProtocol(scheme, backupPath)
	if err != nil || !restored {
		t.Fatalf("unregister restore: restored=%v err=%v", restored, err)
	}
	state, err = readProtocolState(scheme)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Existed || state.DefaultValue != "URL:Original App" || state.Command != foreignCmd {
		t.Fatalf("foreign handler not restored cleanly: %+v", state)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("backup file should be removed after restore")
	}
}

func TestAuthCallbackLoopback(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")

	rvPath := filepath.Join(t.TempDir(), "auth-callback.json")
	ch, cleanup, err := startCallbackServer(rvPath)
	if err != nil {
		t.Fatalf("startCallbackServer: %v", err)
	}
	defer cleanup()

	// Reject request with wrong nonce.
	raw, err := os.ReadFile(rvPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "127.0.0.1:") {
		t.Fatalf("unexpected rendezvous file: %s", raw)
	}
	var rv callbackRendezvous
	if err := json.Unmarshal(raw, &rv); err != nil {
		t.Fatal(err)
	}
	badClient := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	badReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+rv.Addr+"/callback", strings.NewReader("ms-xal-000000004c20a908://auth/?code=bad&state=bad"))
	if err != nil {
		t.Fatal(err)
	}
	badReq.Header.Set(callbackHeader, "wrong-nonce")
	badResp, err := badClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong nonce, got %d", badResp.StatusCode)
	}

	want := "ms-xal-000000004c20a908://auth/?code=testcode&state=teststate"
	if err := sendAuthCallback(t.Context(), rvPath, want); err != nil {
		t.Fatalf("sendAuthCallback: %v", err)
	}
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for callback")
	}

	cleanup()
	if _, err := os.Stat(rvPath); !os.IsNotExist(err) {
		t.Fatalf("rendezvous file not removed on cleanup")
	}
}
