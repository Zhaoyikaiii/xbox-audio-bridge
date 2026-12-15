package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
)

const help = `Xbox Audio Bridge  |  Remote Play audio for macOS
Usage:
  xbox-audio-bridge login [--proxy URL] [--no-browser]
  xbox-audio-bridge consoles [--proxy URL]
  xbox-audio-bridge devices
  xbox-audio-bridge start [same options as run; signs in if needed]
  xbox-audio-bridge update [--check]
  xbox-audio-bridge --version
  xbox-audio-bridge run [--console ID_OR_NAME] [--device NAME_OR_INDEX]
      [--volume 1.0] [--buffer-ms 30] [--proxy URL] [--stats] [--verbose]
      [--reconnect=true] [--mic] [--mic-device NAME_OR_INDEX]

Run login once, enable Remote Play on your Xbox, then run the bridge.
Output and input devices are numbered separately from 1. * marks each system default.
Live keys: m mute   v microphone   +/- volume   s stats   q quit   Ctrl+C stop
Use a command with --help for details.`

const credentialProtection = "macOS Keychain"
const legacyLogin = false
const controlHelp = "m mute   v microphone   +/- volume   s stats   q quit"

func platformCommand(_ context.Context, args []string) error { return unknownCommand(args[0]) }

func prompt(_ context.Context, _ string, _ bool) (string, error) {
	return "", errors.New("legacy XAL login requires Windows")
}

func openBrowser(link string) {
	if err := exec.Command("/usr/bin/open", link).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "Open the URL above manually.")
	}
}
