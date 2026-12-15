package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"

	"xboxpipe/internal/xal"
)

const (
	protocolDesc   = "URL:xboxpipe Auth Protocol"
	callbackHeader = "X-Callback-Nonce"
)

type protocolBackup struct {
	Existed            bool   `json:"existed"`
	DefaultValue       string `json:"default_value,omitempty"`
	DefaultExisted     bool   `json:"default_existed,omitempty"`
	URLProtocolValue   string `json:"url_protocol_value,omitempty"`
	URLProtocolExisted bool   `json:"url_protocol_existed,omitempty"`
	Command            string `json:"command,omitempty"`
	CommandExisted     bool   `json:"command_existed,omitempty"`
}

type callbackRendezvous struct {
	Addr  string `json:"addr"`
	Nonce string `json:"nonce"`
	PID   int    `json:"pid"`
}

func appConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	// Reuse the existing browser protocol backup and callback paths.
	return filepath.Join(dir, "xbox-audio-bridge"), nil
}

func defaultBackupPath() (string, error) {
	dir, err := appConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "protocol-backup.json"), nil
}

func defaultRendezvousPath() (string, error) {
	dir, err := appConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "auth-callback.json"), nil
}

func currentExePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(exe)
}

func protocolKeyPath(scheme string) string {
	return `Software\Classes\` + scheme
}

func protocolCommand(exePath string) string {
	return fmt.Sprintf(`"%s" auth-callback "%%1"`, exePath)
}

func isOwnCommand(cmd string) bool {
	return strings.Contains(strings.ToLower(cmd), ` auth-callback "%1"`)
}

func readProtocolState(scheme string) (protocolBackup, error) {
	var state protocolBackup
	base := protocolKeyPath(scheme)
	k, err := registry.OpenKey(registry.CURRENT_USER, base, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.Existed = true
	if v, _, err := k.GetStringValue(""); err == nil {
		state.DefaultValue = v
		state.DefaultExisted = true
	}
	if v, _, err := k.GetStringValue("URL Protocol"); err == nil {
		state.URLProtocolValue = v
		state.URLProtocolExisted = true
	}
	k.Close()

	ck, err := registry.OpenKey(registry.CURRENT_USER, base+`\shell\open\command`, registry.QUERY_VALUE)
	if err == nil {
		if v, _, err := ck.GetStringValue(""); err == nil {
			state.Command = v
			state.CommandExisted = true
		}
		ck.Close()
	}
	return state, nil
}

func registerProtocol(scheme, exePath, backupPath string) error {
	existing, err := readProtocolState(scheme)
	if err != nil {
		return fmt.Errorf("read existing protocol handler: %w", err)
	}
	if existing.Existed && (!existing.CommandExisted || !isOwnCommand(existing.Command)) {
		if _, statErr := os.Stat(backupPath); errors.Is(statErr, os.ErrNotExist) {
			if err := writeJSONFile(backupPath, existing); err != nil {
				return fmt.Errorf("backup existing protocol handler: %w", err)
			}
		}
	}

	base := protocolKeyPath(scheme)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, base, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create protocol registry key: %w", err)
	}
	if err := k.SetStringValue("", protocolDesc); err != nil {
		k.Close()
		return err
	}
	if err := k.SetStringValue("URL Protocol", ""); err != nil {
		k.Close()
		return err
	}
	if err := k.Close(); err != nil {
		return err
	}

	ck, _, err := registry.CreateKey(registry.CURRENT_USER, base+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("create protocol command key: %w", err)
	}
	if err := ck.SetStringValue("", protocolCommand(exePath)); err != nil {
		ck.Close()
		return err
	}
	return ck.Close()
}

func unregisterProtocol(scheme, backupPath string) (restored bool, err error) {
	base := protocolKeyPath(scheme)
	b, readErr := os.ReadFile(backupPath)
	if readErr == nil {
		var prev protocolBackup
		if err := json.Unmarshal(b, &prev); err != nil {
			return false, fmt.Errorf("parse protocol backup: %w", err)
		}
		if err := deleteKeyTree(registry.CURRENT_USER, base); err != nil {
			return false, err
		}
		if prev.Existed {
			k, _, err := registry.CreateKey(registry.CURRENT_USER, base, registry.SET_VALUE)
			if err != nil {
				return false, err
			}
			if prev.DefaultExisted {
				if err := k.SetStringValue("", prev.DefaultValue); err != nil {
					k.Close()
					return false, err
				}
			}
			if prev.URLProtocolExisted {
				if err := k.SetStringValue("URL Protocol", prev.URLProtocolValue); err != nil {
					k.Close()
					return false, err
				}
			}
			if err := k.Close(); err != nil {
				return false, err
			}
			if prev.CommandExisted {
				ck, _, err := registry.CreateKey(registry.CURRENT_USER, base+`\shell\open\command`, registry.SET_VALUE)
				if err != nil {
					return false, err
				}
				if err := ck.SetStringValue("", prev.Command); err != nil {
					ck.Close()
					return false, err
				}
				if err := ck.Close(); err != nil {
					return false, err
				}
			}
		}
		_ = os.Remove(backupPath)
		return true, nil
	}
	if !errors.Is(readErr, os.ErrNotExist) {
		return false, readErr
	}
	if err := deleteKeyTree(registry.CURRENT_USER, base); err != nil {
		return false, err
	}
	return false, nil
}

func deleteKeyTree(root registry.Key, path string) error {
	k, err := registry.OpenKey(root, path, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	names, err := k.ReadSubKeyNames(-1)
	k.Close()
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := deleteKeyTree(root, path+`\`+name); err != nil {
			return err
		}
	}
	err = registry.DeleteKey(root, path)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

func isProtocolRegisteredToCurrentExe() (registered bool, currentCmd string) {
	exe, err := currentExePath()
	if err != nil {
		return false, ""
	}
	state, err := readProtocolState(xal.Scheme)
	if err != nil || !state.CommandExisted {
		return false, ""
	}
	return strings.EqualFold(state.Command, protocolCommand(exe)), state.Command
}

func runSetup(unregister, status bool) error {
	if unregister && status {
		return errors.New("use either --status or --unregister, not both")
	}
	exe, err := currentExePath()
	if err != nil {
		return err
	}
	backupPath, err := defaultBackupPath()
	if err != nil {
		return err
	}
	if status {
		state, err := readProtocolState(xal.Scheme)
		if err != nil {
			return err
		}
		if !state.Existed || !state.CommandExisted {
			fmt.Printf("Protocol %s:// is not registered in HKCU.\n", xal.Scheme)
			return nil
		}
		match := strings.EqualFold(state.Command, protocolCommand(exe))
		fmt.Printf("Protocol %s:// handler: %s\n", xal.Scheme, state.Command)
		if match {
			fmt.Println("Status: ready (points to this executable).")
		} else {
			fmt.Println("Status: points to a different executable. Run 'xboxpipe setup' to update.")
		}
		return nil
	}
	if unregister {
		restored, err := unregisterProtocol(xal.Scheme, backupPath)
		if err != nil {
			return err
		}
		if restored {
			fmt.Printf("Restored previous %s:// protocol handler.\n", xal.Scheme)
		} else {
			fmt.Printf("Unregistered %s:// protocol handler.\n", xal.Scheme)
		}
		return nil
	}
	if err := registerProtocol(xal.Scheme, exe, backupPath); err != nil {
		return err
	}
	fmt.Printf("Registered %s:// protocol handler in HKCU (no admin required):\n  %s\n", xal.Scheme, protocolCommand(exe))
	fmt.Println("You can now run 'xboxpipe login' and click Continue in your browser for automatic sign-in.")
	return nil
}

func writeJSONFile(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func startCallbackServer(rendezvousPath string) (<-chan string, func(), error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	var nonceBytes [32]byte
	if _, err := rand.Read(nonceBytes[:]); err != nil {
		ln.Close()
		return nil, nil, err
	}
	nonce := hex.EncodeToString(nonceBytes[:])
	ch := make(chan string, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		gotNonce := r.Header.Get(callbackHeader)
		if subtle.ConstantTimeCompare([]byte(gotNonce), []byte(nonce)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		link := strings.TrimSpace(string(body))
		if link == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case ch <- link:
		default:
		}
		w.WriteHeader(http.StatusOK)
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = srv.Serve(ln) }()

	rv := callbackRendezvous{Addr: ln.Addr().String(), Nonce: nonce, PID: os.Getpid()}
	if err := writeJSONFile(rendezvousPath, rv); err != nil {
		_ = srv.Close()
		return nil, nil, err
	}

	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		if b, err := os.ReadFile(rendezvousPath); err == nil {
			var cur callbackRendezvous
			if json.Unmarshal(b, &cur) == nil && cur.Nonce == nonce {
				_ = os.Remove(rendezvousPath)
			}
		}
	}
	return ch, cleanup, nil
}

func sendAuthCallback(ctx context.Context, rendezvousPath, rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return errors.New("missing callback URL")
	}
	b, err := os.ReadFile(rendezvousPath)
	if err != nil {
		return fmt.Errorf("no active login session found (%w); run 'xboxpipe login' first", err)
	}
	var rv callbackRendezvous
	if err := json.Unmarshal(b, &rv); err != nil || rv.Addr == "" || rv.Nonce == "" {
		return errors.New("invalid login callback session file")
	}
	host, _, err := net.SplitHostPort(rv.Addr)
	if err != nil || host != "127.0.0.1" {
		return errors.New("invalid local callback address")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+rv.Addr+"/callback", strings.NewReader(rawURL))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set(callbackHeader, rv.Nonce)

	// Explicitly bypass any HTTP(S)_PROXY for local loopback callback delivery.
	client := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("deliver callback to active login process: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("login callback rejected with status %d", resp.StatusCode)
	}
	return nil
}
