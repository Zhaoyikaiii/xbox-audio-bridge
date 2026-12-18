# xboxpipe

Play Xbox game audio on your PC or Mac over your local network using Xbox Remote Play. Video stays on HDMI, and your controller can stay connected to the console. The microphone starts off on first use.

## Windows screenshots

Click the Xbox tray icon to adjust volume and toggle **串流麦克风** (microphone) and **串流键鼠** (keyboard and mouse). Click anywhere on either row to switch it on or off. Right-click the same icon for shortcuts, input mode, sensitivity, key mapping and HUD settings.

<p align="center">
  <img src="docs/flyout.png" width="368" alt="Main panel with volume, microphone and keyboard/mouse switches and audio output selection">
  <img src="docs/shortcuts.png" width="368" alt="Shortcut editor for keyboard and mouse capture, volume, mute and microphone">
</p>

<p align="center">
  <img src="docs/console-status.png" width="368" alt="Console details showing storage usage, remote features, media playback and audio packet loss">
</p>

The HUD shows your current bindings, audio settings and round-trip latency. The screenshots use sample data.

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

The installer verifies the download and starts the command-line player. Follow the device-code prompt to sign in on first launch. To install without starting a stream, append `-InstallOnly` to the Windows command or `-- --install-only` to the macOS command.

For a manual install, extract the archive and run `.\xboxpipe.exe start` on Windows or `./xboxpipe start` on macOS. Download the archive for your system from [GitHub Releases](https://github.com/Zhaoyikaiii/xboxpipe/releases/latest).

To switch from `xbox-audio-bridge`, run the installer above. xboxpipe can read your existing credentials and settings.

## Use

- Run `consoles` or `devices` to list options. Pass `--console`, `--device`, or `--mic-device` to `start` to select one.
- While streaming, press `v` to toggle the mic, `m` to mute, `+` or `-` to adjust volume, and `q` to quit.
- On Windows, `xboxpipe-tray.exe` and `xboxpipe tray` start idle. Opening the panel or changing settings leaves the Xbox asleep. To start streaming, click the Xbox button at the top left of the panel or choose **连接 Xbox** from the tray menu. Connecting can wake the console. The CLI commands `run` and `start` still connect immediately.
- Press `Ctrl+Alt+X` on Windows to toggle keyboard and mouse control and `Ctrl+Shift+Esc` to release it immediately.
- Run `update` to update the CLI and Windows tray or `update --check` to check for a release. To update the Mac menu bar app too, run the macOS installer again. Quit and reopen the desktop app after updating.

### Start at login

Both desktop apps start idle. **Starting at login is off by default.** Turning it on starts the app for your account when you sign in to the computer. The Xbox stays asleep until you choose to connect. Use the same menu item to turn it off.

- **Windows** — Right-click the Xbox tray icon and select **开机自启（登录 Windows 后）**. Keep the program in a permanent folder. If you move it, turn the option off and back on from the new location.
- **Mac** — Open `~/Applications/xboxpipe.app` or drag the app from the archive to Applications. Click the Xbox menu bar icon and select **登录时自动启动**. If macOS requests approval, allow xboxpipe in System Settings under Login Items.

On Mac, choose **登录 Microsoft 账号…** on first use, then **连接 Xbox** to stream. The menu includes volume, mute and microphone controls. The app and CLI share the saved account and audio preferences. Both Apple silicon and Intel archives include the menu bar app and the standalone CLI. The Mac builds are ad hoc signed and are not notarized.

### Windows tray shortcuts

Audio shortcuts work while Windows controls the keyboard and mouse and while the Xbox has control. They adjust xboxpipe's audio. The laptop volume keys still control Windows.

| Action | Default | Row in **快捷键设置** |
| --- | --- | --- |
| Capture or release keyboard and mouse | `Ctrl+Alt+X` | **切换键鼠** |
| Volume up | `Ctrl+Alt+↑` | **增大音量** |
| Volume down | `Ctrl+Alt+↓` | **减小音量** |
| Mute or unmute playback | `Ctrl+Alt+M` | **静音** |
| Toggle microphone | `Ctrl+Alt+V` | **开关麦克风** |

Right-click the Xbox tray icon or click the bottom-right menu button, then choose **快捷键设置…**. Click an action in the shortcut editor and press a new combination. Press Esc to cancel. If a shortcut is already in use, choose another. The emergency release stays on `Ctrl+Shift+Esc`. A single right Ctrl tap is available only for capture.

The HUD stays visible during capture and appears for two seconds after a global audio shortcut. Uncheck **显示快捷键浮窗 (HUD)** in the tray menu to turn it off. The shortcuts continue to work.

### Saved settings

xboxpipe remembers volume, mute and microphone state across restarts. If you leave the microphone on, it will turn on again when the next session connects. Use `--mic=false` to start with it off and save that choice. An explicit `--volume` overrides the saved volume, including `--volume=0`.

The Windows tray and CLI share `%APPDATA%\xbox-audio-bridge\settings.json`. All five shortcuts, mouse sensitivity, keyboard mode, HUD and Xbox key mapping are saved there too. Keyboard and mouse capture always starts off.

### Xbox key mapping on Windows

Right-click the Xbox tray icon and choose **Xbox 按键映射**. The mapping applies to Xbox input in both native and virtual gamepad modes. Windows shortcuts, including the capture toggle and emergency release, keep using your Windows layout.

While capture is active, **延迟** on the HUD shows the latest network round-trip time to the Xbox in milliseconds. The HUD checks once a second and shows `-- ms` while waiting for a sample. This measures the Remote Play connection only. Game server latency and audio buffering are separate.

| Tray option | `--xbox-keymap` | Behavior |
| --- | --- | --- |
| 自动 | `auto` | Restore physical left Ctrl and Caps Lock if Windows swaps them through Scancode Map. Otherwise follow Windows. |
| 跟随 Windows | `windows` | Send Windows key assignments unchanged. |
| 交换左 Ctrl 和 Caps Lock | `swap` | Swap left Ctrl and Caps Lock for Xbox. |
| 两个键都发送 Ctrl | `ctrl` | Make both keys act as Ctrl. |

For custom bindings, pass comma-separated Windows-to-Xbox key pairs such as `--xbox-keymap="CapsLock=LeftCtrl,LeftCtrl=Tab"`. Pairs apply simultaneously. Custom mappings replace automatic detection. Use `--xbox-keymap=auto` to restore it.

### Console status on Windows

The tray shows the last reported power state and elapsed wait while Xbox prepares the stream. With automatic reconnect enabled, an Xbox reported as on gets one fresh attempt after 20 seconds without progress in the provisioning step. A cold boot or a server queue gets more time. Before retrying, the tray closes the previous session and checks that the same console still reports being on. If preparation fails again, use the top-right retry button.

The Xbox button glows white when connected, turns gray when the stream ends or the console reports sleep or shutdown, and lights up red on a connection or power error. A gray light alone does not confirm that the console is off. The panel shows free space and the same round-trip latency as the HUD.

Tap the lit Xbox button for power state, storage usage, remote management, streaming, media playback and audio packet loss. Tap again or press Esc to return. The top-right buttons reconnect and exit. Click the device name to select an audio output or use the menu button for more options. While connected, the open panel refreshes console information every 30 seconds and streaming statistics every second. A failed status check leaves the stream running.

### Sleep and wake on Windows

On the Xbox, enable Remote features and choose **Settings → General → Power options → Sleep**. Set active hours to cover the times you want to wake it remotely. Energy-saving shutdown prevents remote wake.

Save your game first. Choose **让 Xbox 睡眠** from the tray menu or hold the lit Xbox button for **1.5 seconds**. A green ring fills during the hold. Release early, move outside the button, or press Esc to cancel. Selecting the menu item or completing the hold sends the request immediately without a confirmation dialog. The tray sends one power-off command while the stream is still connected. The console's power settings determine whether it sleeps. Audio and any active microphone can continue during verification.

The tray checks the operation and the selected console's power state. If the remote service returns HTTP 500, the tray checks whether the request took effect without repeating it. If the console remains on, the Windows tray can use the Xbox power menu over the active stream.

The menu fallback works with the Simplified Chinese light Xbox power menu at 1280×720. It requires the Windows Media Foundation H.264 decoder and an idle virtual controller. The tray briefly decodes the video in memory, opens the power menu and checks the highlighted choice after each move. Only a stable match for **关闭主机** triggers confirmation. An unfamiliar layout or stale video stops the sequence. The app saves no screenshots or video. If the menu stays open, press B on your controller to dismiss it.

Xbox power reporting can lag behind a disconnect. The tray shows **正在确认主机是否休眠…** and can check for up to two minutes after the menu action or a console disconnect. Automatic reconnect stays paused if the console sleeps or the stream ends. A failed request leaves a working stream connected.

Tap the gray Xbox button on the paused panel or choose **唤醒并连接 Xbox** from the tray menu to resume. To take control again, click **串流键鼠** or use your capture shortcut. Quitting the tray alone leaves console power unchanged.

## Connection diagnostics

On Windows, right-click the tray icon and choose **打开诊断日志** to open `%LOCALAPPDATA%\xboxpipe\logs\tray.log`. The tray records connection events, keepalive timings, HTTP status codes and reconnect attempts. Power failures identify the step (authorization, submission, operation result or state check) and whether the console still reports being on. The tray keeps the current log and one backup (`tray.log.1`), up to 1 MiB each. The logs stay local and exclude credentials, session URLs and response bodies.

If a keepalive returns HTTP 400 while audio decoding continues, xboxpipe keeps playing and checks again in 30 seconds. The log records `audio_progress=true` and the decoded packet count. A stalled audio stream or failed WebRTC connection still triggers recovery.

For other keepalive failures, two consecutive failures ending in HTTP 400, 401 or 403 allow one fresh connection attempt. A successful keepalive restores that retry. Rejected credential refreshes and explicit session ends still stop automatic reconnect. Use `--reconnect=false` to disable automatic reconnect.

## Build

Install Go 1.27.5 and `just`. On macOS, also install the Xcode Command Line Tools.

```sh
just check
just build
just package
```

Binaries are in `dist/bin/` and archives are in `dist/`.
