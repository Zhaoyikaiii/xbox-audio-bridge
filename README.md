# xboxpipe

Play Xbox game audio on your PC or Mac over your local network using Xbox Remote Play. Video stays on HDMI, and your controller can stay connected to the console. The microphone starts off on first use.

## Windows screenshots

Tap the lit Xbox button to switch between the tray controls and console details.

<p align="center">
  <img src="docs/flyout.png" width="368" alt="Windows tray panel with volume, microphone, keyboard and mouse controls, and audio output selection">
  <img src="docs/console-status.png" width="368" alt="Console details showing storage usage, remote features, media playback and audio packet loss">
</p>

The HUD shows audio settings, round-trip latency and shortcuts while you control the Xbox with your keyboard and mouse. The screenshots use sample data.

<p align="center">
  <img src="docs/hud.png" width="588" alt="Keyboard and mouse HUD showing volume, microphone status, latency and the shortcut to return control to Windows">
</p>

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

### Saved settings

xboxpipe remembers volume, mute and microphone state across restarts. If you leave the microphone on, it will turn on again when the next session connects. Use `--mic=false` to start with it off and save that choice. An explicit `--volume` overrides the saved volume, including `--volume=0`.

The Windows tray and CLI share `%APPDATA%\xbox-audio-bridge\settings.json`. Your toggle shortcut, mouse sensitivity, keyboard mode, HUD and Xbox key mapping are saved there too. Keyboard and mouse capture always starts off.

### Xbox key mapping on Windows

Right-click the tray icon and choose **Xbox 按键映射**. The mapping applies to Xbox input in both native and virtual gamepad modes. Windows shortcuts, including the capture toggle and emergency release, keep using your Windows layout.

While capture is active, **延迟** on the HUD shows the latest network round-trip time to the Xbox in milliseconds. The HUD checks once a second and shows `-- ms` while waiting for a sample. This measures the Remote Play connection only. Game server latency and audio buffering are separate.

| Tray option | `--xbox-keymap` | Behavior |
| --- | --- | --- |
| 自动 | `auto` | Restore physical left Ctrl and Caps Lock if Windows swaps them through Scancode Map. Otherwise follow Windows. |
| 跟随 Windows | `windows` | Send Windows key assignments unchanged. |
| 交换左 Ctrl 和 Caps Lock | `swap` | Swap left Ctrl and Caps Lock for Xbox. |
| 两个键都发送 Ctrl | `ctrl` | Make both keys act as Ctrl. |

For custom bindings, pass comma-separated Windows-to-Xbox key pairs such as `--xbox-keymap="CapsLock=LeftCtrl,LeftCtrl=Tab"`. Pairs apply simultaneously. Custom mappings replace automatic detection. Use `--xbox-keymap=auto` to restore it.

### Console status on Windows

The Xbox button glows white when connected, turns gray when the stream ends or the console reports sleep or shutdown, and lights up red on a connection or power error. A gray light alone does not confirm that the console is off. The panel shows free space and the same round-trip latency as the HUD.

Tap the lit Xbox button for power state, storage usage, remote management, streaming, media playback and audio packet loss. Tap again or press Esc to return. The top-right buttons reconnect and exit. Click the device name to select an audio output or use the menu button for more options. While connected, the open panel refreshes console information every 30 seconds and streaming statistics every second. A failed status check leaves the stream running.

### Sleep and wake on Windows

On the Xbox, enable Remote features and choose **Settings → General → Power options → Sleep**. Set active hours to cover the times you want to wake it remotely. Energy-saving shutdown prevents remote wake.

Save your game first. Choose **让 Xbox 睡眠** from the tray menu or hold the lit Xbox button for **1.5 seconds**. A green ring fills during the hold. Release early, move outside the button, or press Esc to cancel. Selecting the menu item or completing the hold sends the request immediately without a confirmation dialog. The tray disconnects the stream and sends the normal Xbox power-off command. The console's power settings determine whether it sleeps. Automatic reconnect stays paused, even if the command cannot be confirmed.

Tap the gray Xbox button on the paused panel or choose **唤醒并连接 Xbox** from the tray menu to resume. Keyboard and mouse capture still requires your toggle shortcut. Quitting the tray alone leaves console power unchanged.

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
