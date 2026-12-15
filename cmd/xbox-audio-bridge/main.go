// Command xbox-audio-bridge plays the audio of an Xbox Remote Play session.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"xbox-audio-bridge/internal/audio"
	"xbox-audio-bridge/internal/bridge"
	"xbox-audio-bridge/internal/config"
	"xbox-audio-bridge/internal/release"
	"xbox-audio-bridge/internal/transport"
	"xbox-audio-bridge/internal/xal"
)

// Set from the GitHub Release tag when packaging.
var version = "dev"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := execute(ctx, os.Args[1:])
	cancel()
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return nil
}

func unknownCommand(name string) error {
	return fmt.Errorf("unknown command %q, see --help", name)
}

func execute(ctx context.Context, args []string) error {
	if len(args) == 0 {
		fmt.Println(help)
		return nil
	}
	cmd := args[0]
	switch cmd {
	case "-h", "--help", "help":
		fmt.Println(help)
		return nil
	case "version", "--version":
		if len(args) > 1 {
			return fmt.Errorf("unexpected argument %q", args[1])
		}
		fmt.Println(version)
		return nil
	case "update":
		return update(ctx, args[1:])
	case "run", "start":
		opts, err := bridge.Parse(args[1:], false)
		if err != nil {
			return err
		}
		ds, err := audio.Devices()
		if err != nil {
			return fmt.Errorf("enumerate audio outputs: %w", err)
		}
		if _, err := audio.Select(ds, opts.Device); err != nil {
			return err
		}
		if cmd == "start" {
			store, err := config.Default()
			if err != nil {
				return err
			}
			switch _, err := store.Load(); {
			case errors.Is(err, os.ErrNotExist):
				if err := execute(ctx, []string{"login", "--proxy", opts.Proxy}); err != nil {
					return err
				}
			case err != nil:
				return fmt.Errorf("load credentials (run login to sign in again): %w", err)
			}
		}
		return run(ctx, bridge.New(opts))
	case "login", "consoles", "devices":
	default:
		return platformCommand(ctx, args)
	}

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	var proxy, method string
	var noBrowser bool
	if cmd != "devices" {
		fs.StringVar(&proxy, "proxy", "", "HTTP(S) or SOCKS5 proxy URL, defaults to environment")
	}
	if cmd == "login" {
		if legacyLogin {
			fs.StringVar(&method, "method", "msal", "sign-in method: msal (device code, recommended) or xal (browser callback)")
		}
		fs.BoolVar(&noBrowser, "no-browser", false, "only print the sign-in URL")
	}
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	if cmd == "devices" {
		ds, err := audio.Devices()
		if err != nil {
			return fmt.Errorf("enumerate audio outputs: %w", err)
		}
		printDevices("Output Devices", ds)
		ds, err = audio.InputDevices()
		if err != nil {
			return fmt.Errorf("enumerate microphones: %w", err)
		}
		printDevices("Input (Microphone) Devices", ds)
		return nil
	}
	client, err := transport.Client(proxy)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	store, err := config.Default()
	if err != nil {
		return err
	}
	auth := xal.Client{HTTP: client, Store: store}
	if cmd == "login" {
		switch strings.ToLower(strings.TrimSpace(method)) {
		case "", "msal":
			err = auth.LoginDeviceCode(ctx, func(dc xal.DeviceCode) {
				fmt.Printf("\nOpen in browser: %s\nEnter code:      %s\n\nWaiting for Microsoft sign-in confirmation...\n", dc.VerificationURI, dc.UserCode)
				if !noBrowser {
					openBrowser(dc.VerificationURI)
				}
			})
		case "xal":
			err = auth.Login(ctx, func(link string) (string, error) { return prompt(ctx, link, noBrowser) })
		default:
			return fmt.Errorf("unknown --method %q (expected msal or xal)", method)
		}
		if err == nil {
			fmt.Printf("Signed in. Credentials protected with %s.\n", credentialProtection)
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

func update(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	check := fs.Bool("check", false, "check the latest release tag without installing it")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client := release.NewClient()
	if *check {
		tag, newer, err := client.Available(ctx, version)
		if err != nil {
			return err
		}
		if newer {
			fmt.Printf("Update available: %s → %s. Run xbox-audio-bridge update to install it.\n", version, tag)
		} else {
			fmt.Printf("Installed: %s. Latest release: %s.\n", version, tag)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	tag, installed, err := client.Update(ctx, exe, version)
	if err != nil {
		return err
	}
	if installed {
		fmt.Printf("Updated %s → %s. Start a new session to use the updated version.\n", version, tag)
	} else {
		fmt.Printf("Installed: %s. Latest release: %s.\n", version, tag)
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
