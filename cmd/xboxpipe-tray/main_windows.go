// Command xboxpipe-tray is the Windows GUI subsystem entry point.
package main

import (
	"context"
	"errors"
	"flag"
	"os"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/tray"
)

func main() {
	opts, err := bridge.Parse(os.Args[1:], true)
	if errors.Is(err, flag.ErrHelp) {
		tray.Message("xboxpipe-tray.exe [--console ID] [--device NAME] [--mic-device NAME] [--mic] [--volume 1.0] [--buffer-ms 30] [--proxy URL] [--reconnect=true] [--hotkey Ctrl+Alt+X] [--kbm-mode native|gamepad] [--kbm-hud=true] [--mouse-sens 1.0] [--xbox-keymap auto|windows|swap|ctrl]\n启动后保持待连接。点击面板左上角的 Xbox 键开始串流，连接可能唤醒主机。\n键鼠默认关闭（原生键鼠模式），按 Ctrl+Shift+Esc 紧急交还电脑。\n自动保存音量、静音和麦克风开关。可用 --mic=false 关闭麦克风。")
		return
	}
	if err == nil {
		err = tray.Run(context.Background(), opts)
	}
	if err != nil {
		tray.Message(err.Error())
		os.Exit(1)
	}
}
