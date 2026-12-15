# Xbox Audio Bridge

把同一局域网内的 Xbox 游戏声音播放到电脑。游戏画面仍通过 HDMI 输出到显示器，手柄可以继续连在 Xbox 上。程序通过 Xbox Remote Play 接收音频，麦克风默认关闭。

## 下载

从 [GitHub Releases](https://github.com/Zhaoyikaiii/xbox-audio-bridge/releases/latest) 下载并解压对应版本。

| 系统 | 下载文件 | 功能 |
| --- | --- | --- |
| Windows 10 / 11（x64） | `xbox-audio-bridge-windows-amd64.zip` | 命令行、托盘、键鼠接管 |
| macOS 13+（Apple 芯片） | `xbox-audio-bridge-macos-arm64.tar.gz` | 命令行 |
| macOS 13+（Intel） | `xbox-audio-bridge-macos-amd64.tar.gz` | 命令行 |

## 使用

1. 在 Xbox 的「设置 → 设备和连接 → 远程功能」中启用远程功能，并让 Xbox 和电脑连到同一局域网。
2. 在解压目录打开终端，运行 `login`。按终端提示输入设备码，用 Xbox 上的同一微软账号登录。
3. 启动音频连接。

| 操作 | Windows PowerShell | macOS 终端 |
| --- | --- | --- |
| 登录 | `./xbox-audio-bridge.exe login` | `./xbox-audio-bridge login` |
| 播放 | `./xbox-audio-bridge.exe run` | `./xbox-audio-bridge run` |

- 有多台主机时，用 `consoles` 查看主机，在 `run` 后加 `--console "主机名"`。用 `devices` 查看音频设备，传 `--device` 或 `--mic-device` 选择编号。
- 播放时按 `v` 开关麦克风，`m` 静音，`+` / `-` 调音量，`q` 退出。macOS 首次开麦时按系统提示授权。
- Windows 登录后可双击 `xbox-audio-bridge-tray.exe` 使用托盘。默认用 `Ctrl+Alt+X` 切换键鼠接管，`Ctrl+Shift+Esc` 紧急释放。

## 从源码构建

需要 Go 1.27.5 和 [just](https://just.systems/)。macOS 还需要 Xcode Command Line Tools。

```sh
just check
just build
just package
```

可执行文件在 `dist/bin/`，压缩包在 `dist/`。
