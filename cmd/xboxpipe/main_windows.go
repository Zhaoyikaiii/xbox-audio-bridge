package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/windows"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/tray"
)

const help = `xboxpipe  |  Remote Play audio for Windows
Usage:
  xboxpipe login [--method msal|xal] [--proxy URL] [--no-browser]
  xboxpipe setup [--status] [--unregister]
  xboxpipe consoles [--proxy URL]
  xboxpipe devices
  xboxpipe start [same options as run; signs in if needed]
  xboxpipe update [--check]
  xboxpipe --version
  xboxpipe run [--console ID_OR_NAME] [--device NAME_OR_INDEX]
      [--volume 1.0] [--buffer-ms 30] [--proxy URL] [--stats] [--verbose]
      [--reconnect=true] [--mic] [--mic-device NAME_OR_INDEX]
      [--hotkey Ctrl+Alt+X] [--kbm-mode native|gamepad] [--kbm-hud=true] [--mouse-sens 1.0]
      [--xbox-keymap auto|windows|swap|ctrl|CapsLock=LeftCtrl,LeftCtrl=Tab]
  xboxpipe tray [same options as run, waits for manual connection]

Run login once (uses Microsoft device code by default), enable Remote Play on your Xbox, then run the bridge.
Output and input devices are numbered separately from 1. * marks each Windows default.
Only HTTP signaling uses proxy settings. ICE uses direct UDP.
Live keys: k keyboard/mouse   v microphone   m mute   +/- volume   s stats   q quit   Ctrl+C stop
Keyboard/mouse starts OFF (default native mode). Global toggle Ctrl+Alt+X. Emergency release Ctrl+Shift+Esc.
Global audio defaults are Ctrl+Alt+Up/Down for volume, Ctrl+Alt+M for mute and Ctrl+Alt+V for mic.
Right-click the Xbox tray icon and choose 快捷键设置 to edit capture and audio shortcuts.
Volume, mute and microphone settings are remembered. Use --mic=false to turn the microphone off.
--hotkey, --kbm-mode, --kbm-hud, --xbox-keymap and --mouse-sens (0.2 to 3.0) save your preferences for run and tray.
Use a command with --help for details.`

const credentialProtection = "Windows DPAPI"
const legacyLogin = true
const controlHelp = "k keyboard/mouse   m mute   v microphone   +/- volume   s stats   q quit"

func platformCommand(ctx context.Context, args []string) error {
	switch args[0] {
	case "setup":
		fs := flag.NewFlagSet("setup", flag.ContinueOnError)
		status := fs.Bool("status", false, "show current ms-xal protocol registration status")
		unregister := fs.Bool("unregister", false, "remove or restore previous ms-xal protocol handler")
		if err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		return runSetup(*unregister, *status)
	case "auth-callback":
		if len(args) != 2 {
			return errors.New("auth-callback requires the redirect URL argument")
		}
		path, err := defaultRendezvousPath()
		if err != nil {
			return err
		}
		return sendAuthCallback(ctx, path, args[1])
	case "tray":
		opts, err := bridge.Parse(args[1:], true)
		if err != nil {
			return err
		}
		return tray.Run(ctx, opts)
	default:
		return unknownCommand(args[0])
	}
}

func openBrowser(link string) {
	ptr, err := windows.UTF16PtrFromString(link)
	if err == nil {
		err = windows.ShellExecute(0, nil, ptr, nil, nil, windows.SW_SHOWNORMAL)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Open the URL above manually.")
	}
}

func prompt(ctx context.Context, link string, noBrowser bool) (string, error) {
	var callbackCh <-chan string
	registered, _ := isProtocolRegisteredToCurrentExe()
	if rvPath, err := defaultRendezvousPath(); err == nil {
		if ch, cleanup, srvErr := startCallbackServer(rvPath); srvErr == nil {
			defer cleanup()
			callbackCh = ch
		}
	}

	fmt.Printf("Sign in with the Xbox account at:\n\n%s\n\n", link)
	if !noBrowser {
		openBrowser(link)
	}
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil && windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT) == nil {
		defer windows.SetConsoleMode(h, mode)
	}
	if registered && callbackCh != nil {
		fmt.Print("Waiting for automatic browser callback (click Continue -> Open), or paste the ms-xal-... URL and press Enter: ")
	} else {
		fmt.Println("Tip: run 'xboxpipe setup' once so browser sign-in completes automatically.")
		fmt.Print("Paste the full ms-xal-000000004c20a908://auth/?code=...&state=... URL and press Enter: ")
	}
	defer fmt.Println()
	ch := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(os.Stdin).ReadString('\n'); ch <- line }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case redirectURL := <-callbackCh:
		fmt.Print("\nReceived browser sign-in callback.")
		return redirectURL, nil
	case line := <-ch:
		if strings.TrimSpace(line) == "" {
			return "", errors.New("no redirect URL received")
		}
		return line, nil
	}
}
