# xboxpipe

Play Xbox game audio on your PC or Mac over your local network using Xbox Remote Play. Video stays on HDMI, and your controller can stay connected to the console. The microphone is off by default.

## Install

Enable **Remote features** under **Settings → Devices & connections** on your Xbox. Connect your computer and console to the same network.

Use these commands once a release includes xboxpipe.

**Windows 10/11 (x64)**

```powershell
& ([scriptblock]::Create((irm 'https://github.com/Zhaoyikaiii/xboxpipe/releases/latest/download/install.ps1')))
```

**macOS 13+ (Apple silicon or Intel)**

```sh
installer="$(curl -fsSL https://github.com/Zhaoyikaiii/xboxpipe/releases/latest/download/install.sh)" && /bin/bash -c "$installer"
```

The installer verifies the download and starts xboxpipe. Follow the device-code prompt to sign in on first launch.

For a manual install, extract the archive and run `.\xboxpipe.exe start` on Windows or `./xboxpipe start` on macOS. For v0.2.0, use the `xbox-audio-bridge` executable with `start`. Download the archive for your system from [GitHub Releases](https://github.com/Zhaoyikaiii/xboxpipe/releases/latest).

To switch from `xbox-audio-bridge`, install a release that includes xboxpipe. It can read your existing credentials and settings.

## Use

- Run `consoles` or `devices` to list options. Pass `--console`, `--device`, or `--mic-device` to `start` to select one.
- While streaming, press `v` to toggle the mic, `m` to mute, `+` or `-` to adjust volume, and `q` to quit.
- On Windows, open `xboxpipe-tray.exe` after signing in. Press `Ctrl+Alt+X` to toggle keyboard and mouse control and `Ctrl+Shift+Esc` to release it immediately.
- Run `update` to install the latest release or `update --check` to check for it. Restart the Windows tray app after an update.

## Build

Install Go 1.27.5 and `just`. On macOS, also install the Xcode Command Line Tools.

```sh
just check
just build
just package
```

Binaries are in `dist/bin/` and archives are in `dist/`.
