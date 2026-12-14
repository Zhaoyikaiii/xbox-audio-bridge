// Command xbox-audio-bridge plays the audio of an Xbox Remote Play session.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"xbox-audio-bridge/internal/audio"
	"xbox-audio-bridge/internal/bridge"
	"xbox-audio-bridge/internal/config"
	"xbox-audio-bridge/internal/transport"
	"xbox-audio-bridge/internal/tray"
	"xbox-audio-bridge/internal/xal"
)

const help = `Xbox Audio Bridge  |  Remote Play audio for Windows
Usage:
  xbox-audio-bridge login [--method msal|xal] [--proxy URL] [--no-browser]
  xbox-audio-bridge setup [--status] [--unregister]
  xbox-audio-bridge consoles [--proxy URL]
  xbox-audio-bridge devices
  xbox-audio-bridge run [--console ID_OR_NAME] [--device NAME_OR_INDEX]
      [--volume 1.0] [--buffer-ms 30] [--proxy URL] [--stats] [--verbose]
      [--reconnect=true] [--mic] [--mic-device NAME_OR_INDEX]
      [--hotkey Ctrl+Alt+X] [--kbm-mode native|gamepad] [--kbm-hud=true] [--mouse-sens 1.0]
  xbox-audio-bridge tray [same options as run]

Run login once (uses Microsoft device code by default), enable Remote Play on your Xbox, then run the bridge.
Output and input devices are numbered separately from 1. * marks each Windows default.
Only HTTP signaling uses proxy settings. ICE uses direct UDP.
Live keys: k keyboard/mouse   v microphone   m mute   +/- volume   s stats   q quit   Ctrl+C stop
Keyboard/mouse starts OFF (default native mode). Global toggle Ctrl+Alt+X. Emergency release Ctrl+Shift+Esc.
--hotkey, --kbm-mode, --kbm-hud and --mouse-sens (0.2 to 3.0) save your preferences for run and tray.
Use a command with --help for details.`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := execute(ctx, os.Args[1:])
	cancel()
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

type options struct {
	proxy, loginMethod                      string
	noBrowser, setupStatus, setupUnregister bool
}

func execute(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Println(help)
		return nil
	}
	var o options
	cmd := args[0]
	if cmd == "tray" || cmd == "run" {
		opts, err := bridge.Parse(args[1:], cmd == "tray")
		if err != nil {
			return err
		}
		if opts.Tray {
			return tray.Run(ctx, opts)
		}
		ds, err := audio.Devices()
		if err != nil {
			return fmt.Errorf("enumerate Windows outputs: %w", err)
		}
		if _, err = audio.Select(ds, opts.Device); err != nil {
			return err
		}
		return run(ctx, bridge.New(opts))
	}
	if cmd == "auth-callback" {
		if len(args) != 2 {
			return errors.New("auth-callback requires the redirect URL argument")
		}
		rvPath, err := defaultRendezvousPath()
		if err != nil {
			return err
		}
		return sendAuthCallback(ctx, rvPath, args[1])
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	if cmd != "devices" && cmd != "setup" {
		fs.StringVar(&o.proxy, "proxy", "", "HTTP(S) or SOCKS5 proxy URL, defaults to environment")
	}
	switch cmd {
	case "setup":
		fs.BoolVar(&o.setupStatus, "status", false, "show current ms-xal protocol registration status")
		fs.BoolVar(&o.setupUnregister, "unregister", false, "remove or restore previous ms-xal protocol handler")
	case "login":
		fs.StringVar(&o.loginMethod, "method", "msal", "sign-in method: msal (device code, recommended) or xal (browser callback)")
		fs.BoolVar(&o.noBrowser, "no-browser", false, "only print the sign-in URL")
	case "consoles", "devices":
	default:
		return fmt.Errorf("unknown command %q, see --help", cmd)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if cmd == "setup" {
		return runSetup(o.setupUnregister, o.setupStatus)
	}
	if cmd == "devices" {
		ds, err := audio.Devices()
		if err != nil {
			return fmt.Errorf("enumerate Windows outputs: %w", err)
		}
		printDevices("Output Devices", ds)
		ds, err = audio.InputDevices()
		if err != nil {
			return fmt.Errorf("enumerate Windows inputs: %w", err)
		}
		printDevices("Input (Microphone) Devices", ds)
		return nil
	}
	httpClient, err := transport.Client(o.proxy)
	if err != nil {
		return err
	}
	defer httpClient.CloseIdleConnections()
	store, err := config.Default()
	if err != nil {
		return err
	}
	auth := xal.Client{HTTP: httpClient, Store: store}
	if cmd == "login" {
		switch strings.ToLower(strings.TrimSpace(o.loginMethod)) {
		case "", "msal":
			err = auth.LoginDeviceCode(ctx, func(dc xal.DeviceCode) {
				fmt.Printf("\nOpen in browser: %s\nEnter code:      %s\n\nWaiting for Microsoft sign-in confirmation...\n", dc.VerificationURI, dc.UserCode)
				if !o.noBrowser {
					openBrowser(dc.VerificationURI)
				}
			})
		case "xal":
			err = auth.Login(ctx, func(link string) (string, error) { return prompt(ctx, link, o.noBrowser) })
		default:
			return fmt.Errorf("unknown --method %q (expected msal or xal)", o.loginMethod)
		}
		if err == nil {
			fmt.Println("Signed in. Credentials protected with Windows DPAPI.")
		}
		return err
	}
	list, err := bridge.Consoles(ctx, auth)
	if err != nil {
		return err
	}
	for _, c := range list {
		fmt.Printf("%s  %s  %s  %s\n", c.Name, c.ID, c.Model, c.Power)
	}
	return nil
}

func printDevices(title string, ds []audio.Device) {
	fmt.Println(title)
	if len(ds) == 0 {
		fmt.Println("  No active devices.")
	}
	for _, d := range ds {
		mark := " "
		if d.Default {
			mark = "*"
		}
		fmt.Printf("%s [%d] %s\n", mark, d.Index, d.Name)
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
		fmt.Println("Tip: run 'xbox-audio-bridge setup' once so browser sign-in completes automatically.")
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
