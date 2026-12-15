# xboxpipe

Play Xbox game audio on your PC or Mac over your local network using Xbox Remote Play. Video stays on HDMI, and your controller can stay connected to the console. The microphone is off by default.

## Install

Enable **Remote features** under **Settings → Devices & connections** on your Xbox. Connect your computer and console to the same network.

**Windows 10/11 (x64)**

```powershell
& ([scriptblock]::Create((irm 'https://github.com/Zhaoyikaiii/xboxpipe/releases/latest/download/install.ps1')))
```

**macOS 13+ (Apple silicon or Intel)**

```sh
installer="$(curl -fsSL https://github.com/Zhaoyikaiii/xboxpipe/releases/latest/download/install.sh)" && /bin/bash -c "$installer"
```

The installer verifies the download and starts xboxpipe. Follow the device-code prompt to sign in on first launch.

For a manual install, extract the archive and run `.\xboxpipe.exe start` on Windows or `./xboxpipe start` on macOS. Download the archive for your system from [GitHub Releases](https://github.com/Zhaoyikaiii/xboxpipe/releases/latest).

To switch from `xbox-audio-bridge`, run the installer above. xboxpipe can read your existing credentials and settings.

## Use

- Run `consoles` or `devices` to list options. Pass `--console`, `--device`, or `--mic-device` to `start` to select one.
- While streaming, press `v` to toggle the mic, `m` to mute, `+` or `-` to adjust volume, and `q` to quit.
- On Windows, open `xboxpipe-tray.exe` after signing in. Press `Ctrl+Alt+X` to toggle keyboard and mouse control and `Ctrl+Shift+Esc` to release it immediately.
- Run `update` to install the latest release or `update --check` to check for it. Restart the Windows tray app after an update.

## Connection diagnostics

On Windows, right-click the tray icon and choose **打开诊断日志** to open `%LOCALAPPDATA%\xboxpipe\logs\tray.log`. The tray records connection events, keepalive timings, HTTP status codes and reconnect attempts. It keeps the current log and one backup (`tray.log.1`), up to 1 MiB each. The logs stay local and exclude credentials, session URLs and response bodies.

After two consecutive keepalive failures, a final HTTP 400, 401 or 403 triggers one fresh connection attempt. A successful keepalive restores that retry. Rejected credential refreshes and explicit session ends still stop automatic reconnect. Use `--reconnect=false` to disable automatic reconnect.

## Build

Install Go 1.27.5 and `just`. On macOS, also install the Xcode Command Line Tools.

```sh
just check
just build
just package
```

Binaries are in `dist/bin/` and archives are in `dist/`.
