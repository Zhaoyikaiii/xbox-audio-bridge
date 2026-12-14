# Xbox Audio Bridge

让 Windows 播放同一局域网内的 Xbox 游戏声音。显示器继续接 Xbox 的 HDMI，手柄继续配对主机。**麦克风默认关闭**，开启后可把 Windows 麦克风的声音传给 Xbox。程序不发送按键或摇杆输入，不解码或显示视频。Remote Play 仍会传输 H.264，程序请求 720p 并直接丢弃视频包。主机决定实际画质和帧率。

## 首次使用

1. 在 Xbox 的「设置 → 设备和连接 → 远程功能」中启用远程功能。用同一 Xbox 账号登录，首次测试时让主机保持开机。优先使用网线，避免访客 Wi-Fi 或无线客户端隔离。
2. 在 `xbox-audio-bridge.exe` 所在目录打开 PowerShell，运行登录（默认使用与 Greenlight v3 一致的微软设备码登录，无需手动复制跳转链接）：

```powershell
.\xbox-audio-bridge.exe login
```

3. 浏览器会自动打开 `https://www.microsoft.com/link`，输入终端里显示的 8 位验证码并确认登录，终端会自动完成认证并加密保存凭据。
   - 如需切换旧版 XAL 协议回调登录，可先执行 `.\xbox-audio-bridge.exe setup` 注册当前用户协议处理器，再运行 `.\xbox-audio-bridge.exe login --method xal`。如需取消或恢复原有协议注册，运行 `.\xbox-audio-bridge.exe setup --unregister`；查看状态运行 `.\xbox-audio-bridge.exe setup --status`。用 `login --no-browser` 可手动打开登录链接。
4. 查看主机、扬声器和麦克风。

```powershell
.\xbox-audio-bridge.exe consoles
.\xbox-audio-bridge.exe devices
```

只有一台主机时自动选择。多台主机首次用 `--console` 指定完整名称或 ID，以后会记住选择。输出和输入设备各自从 1 开始编号，星号标记 Windows 默认设备。可指定编号或唯一匹配的设备名称。

## 托盘模式

![托盘面板示例，音量为 100%，麦克风已开启](docs/flyout.png)

登录后双击 `xbox-audio-bridge-tray.exe`，程序直接进入 Windows 通知区域，不显示控制台。若图标被折叠，请在任务栏右侧的隐藏图标中查找。已有 `run` 会话时先按 `q` 退出，避免两个会话争用同一台主机。两种托盘入口共用一个实例，重复启动会打开现有面板。

- **左键**打开或收起面板。点击面板外或按 Esc 也会收起。绿色图标表示已连接，灰绿色表示正在连接或已断开，灰色表示静音，亮点表示麦克风已开启。
- **音量**可拖动或用滚轮调到 0%–200%，滑块在 100% 附近吸附。点击扬声器可以静音或恢复。静音只影响本机播放，麦克风会保持当前状态。
- **麦克风**点开关即可开启或关闭。首次开启需要主机接受语音协商。显示「已开启」后才开始传送。关闭会停止上行并释放 Windows 麦克风，同一会话再次开启会复用已协商的语音通道。收起面板不会关麦。
- **右键**打开菜单，可切换输出设备或麦克风，重新连接主机，或退出并清理会话。点面板底部的设备名也能打开菜单。选定麦克风本身不会开启语音。
- **未登录**时先执行 `xbox-audio-bridge.exe login`，完成后点击「重连」。若有多台主机，可先通过下面的命令指定主机。

```powershell
.\xbox-audio-bridge.exe tray --console "Xbox" --device 1 --mic-device 1 --volume 1.0 --buffer-ms 30
.\xbox-audio-bridge-tray.exe --console "Xbox" --reconnect=true
```

任选一种启动方式。需要开机自启时，按 Win+R 输入 `shell:startup`，把 `xbox-audio-bridge-tray.exe` 的快捷方式放进打开的目录。登录 Windows 后会自动尝试连接。快捷方式省略 `--mic` 即可保持每次启动时关麦。

## 命令行模式

```powershell
.\xbox-audio-bridge.exe run --console "Xbox" --device 1 --buffer-ms 30 --volume 0.8 --stats --verbose
```

交互终端中按 `v` 开关麦克风，`m` 静音或恢复，`+` / `-` 每次调整 5%，`s` 查看统计，`q` 或 Ctrl+C 退出。退出时等待程序清理串流会话。意外断线默认按 1 至 30 秒退避重连，`--reconnect=false` 可关闭重连。

两个模式均支持 `--mic-device` 选择输入和 `--mic` 在连接后自动开麦。只传 `--mic-device` 会保持默认关闭。断线时释放麦克风，同一进程重连后沿用开关设置。麦克风打开失败会显示错误并关闭开关，游戏声音继续播放。

```powershell
.\xbox-audio-bridge.exe run --mic --mic-device 1 --stats
```

刷新令牌、串流令牌、设备密钥和主机选择保存在 `%APPDATA%\xbox-audio-bridge\tokens.json`，使用当前 Windows 用户的 DPAPI 加密。后续运行自动刷新。请勿分享登录链接、回调地址或令牌文件。换账号时重新运行 `login`，清除本机登录信息时先退出程序，再删除此文件。

## 国内网络与代理

登录和信令使用 HTTPS，媒体通过 WebRTC 直连 UDP。可为当前 PowerShell 会话设置代理，按实际端口替换示例。

```powershell
$env:HTTPS_PROXY = "http://127.0.0.1:7890"
$env:HTTP_PROXY = $env:HTTPS_PROXY
.\xbox-audio-bridge.exe login
.\xbox-audio-bridge.exe run --stats
```

也可对 `login`、`consoles`、`tray` 或 `run` 单次指定 `--proxy http://127.0.0.1:7890`。浏览器使用自身的网络配置。全局 VPN 或 TUN 模式需让局域网网段直连。按 `s` 检查 ICE 两端 IP，与电脑和主机的局域网地址核对。仅凭 `host` 字样无法确认实际路由。

## 排查声音问题

- **看不到主机或登录失败**　核对账号、远程功能、系统时间和代理。用 `--verbose` 查看会话阶段。若出现 401 或令牌过期提示，重新运行 `login`。
- **ICE 一直 pending 或没有音频包**　确认两台设备可互访，检查 Windows 防火墙的专用网络 UDP 权限，退出占用主机的其他远程串流。强制结束进程或断网可能导致会话暂时残留。
- **有包但听不到**　检查 `invalid`、Windows 音量混合器、输出设备及静音状态。用 `devices` 确认编号，再传入 `--device`。更换设备后重启 `run`。
- **断音或延迟**　`--buffer-ms` 设置 PCM 队列上限（10–250 ms，默认 30）。若 `underruns` 持续增长，先试 45 或 60。若 `dropped` 持续增长，避免把缓冲调到小于单个音频包的时长。`lost` 和 `late` 表示 RTP 序号缺口和迟到包。实际延迟还包括主机编码、网络、Windows 音频引擎及耳机，低延迟优先用有线耳机。`--volume` 范围为 0–2，默认 1。

## 验证语音聊天

建议佩戴耳机，避免扬声器的游戏声音回到麦克风。加入 Xbox 派对或游戏语音后开麦，请另一位成员确认能否听见你。关麦后确认对方不再听见，游戏声音应继续播放。没有其他程序使用麦克风时，Windows 麦克风占用提示应随之消失。

若无法开麦，检查 Windows「隐私和安全性 → 麦克风」中是否允许桌面应用访问，确认输入设备可用。按 `s` 查看 `mic live`、`sent` 和 `error`。如果 `sent` 持续增加但对方听不到，检查 Xbox 派对静音、游戏内语音设置及账号通信权限。计数反映本地已写出的 Opus 包，最终是否能听到需通过主机确认。

## 从源码构建

Windows x64，Go 1.27.5 或更高版本。只需分发生成的 EXE。依赖下载较慢时可设置 `$env:GOPROXY = "https://goproxy.cn,direct"`。

```powershell
$env:CGO_ENABLED = "0"
go vet ./...
go test -count=1 -v ./...
go build -trimpath -ldflags="-s -w" -o xbox-audio-bridge.exe ./cmd/xbox-audio-bridge
go build -trimpath -ldflags="-s -w -H=windowsgui" -o xbox-audio-bridge-tray.exe ./cmd/xbox-audio-bridge-tray
```

托盘界面通过 Go 调用 Win32、GDI 和 DWM。语音由 WASAPI 采集为 48 kHz 单声道，每 20 ms 编码 960 个采样。当前 `go-opus v1.5.0` 编码器仅支持 CELT 音频模式，使用 32 kbit/s 目标码率。程序无需 CGo、WebView2 或额外的编解码 DLL。

默认测试会枚举输入设备，在默认输出上短暂播放静音，并用合成波形和本机 Pion 双端连接验证语音协商、收发和关麦。默认不会采集真实语音。需要测试真实设备时，可临时设置 `$env:XBOX_TEST_CAPTURE = "1"` 后运行 `go test -count=1 -v ./internal/audio`，程序会两次打开默认麦克风，各收一帧后立即丢弃并关闭。设置 `$env:XBOX_TEST_SHELL = "1"` 后运行 `go test -count=1 -v ./internal/tray` 可检查真实托盘图标的添加、修改和删除。
