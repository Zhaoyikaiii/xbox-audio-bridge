// Command xbox-audio-bridge-tray is the Windows GUI subsystem entry point.
package main

import (
	"context"
	"errors"
	"flag"
	"os"

	"xbox-audio-bridge/internal/bridge"
	"xbox-audio-bridge/internal/tray"
)

func main() {
	opts, err := bridge.Parse(os.Args[1:], true)
	if errors.Is(err, flag.ErrHelp) {
		tray.Message("xbox-audio-bridge-tray.exe [--console ID] [--device NAME] [--mic-device NAME] [--mic] [--volume 1.0] [--buffer-ms 30] [--proxy URL] [--reconnect=true] [--hotkey Ctrl+Alt+X] [--kbm-mode native|gamepad] [--kbm-hud=true] [--mouse-sens 1.0]\n键鼠默认关闭（原生键鼠模式），按 Ctrl+Shift+Esc 紧急交还电脑。")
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
