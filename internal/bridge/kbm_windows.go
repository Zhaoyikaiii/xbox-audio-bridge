package bridge

import (
	"fmt"
	"os"

	"xbox-audio-bridge/internal/config"
	"xbox-audio-bridge/internal/kbm"
)

const keyboardMouseAvailable = true

func (b *Controller) openInput() {
	i := &b.input
	i.mu.Lock()
	defer i.mu.Unlock()
	if b.ctx.Err() != nil {
		return
	}
	d, err := kbm.Open(func(on bool, reason error) {
		b.mu.Lock()
		start := b.onKBMStart
		b.mu.Unlock()
		if on && start != nil {
			start()
			return
		}
		b.switchInput(on, false, reason)
	})
	if err == nil {
		i.device = d
		h, _ := kbm.ParseHotkey(b.KBMHotkey())
		err = d.SetHotkey(h)
		if err == nil && (b.opts.Hotkey != "" || b.opts.KBMMode != "" || b.opts.KBMHUDSet || b.opts.MouseSensitivity != 0) {
			err = config.SaveSettings(config.Settings{ToggleHotkey: h.String(), KBMMode: b.KBMMode(), HideKBMHUD: !b.KBMHUD(), MouseSensitivity: b.MouseSensitivity()})
		}
	}
	if err != nil {
		b.mu.Lock()
		b.state.KBMError = err.Error()
		b.mu.Unlock()
	}
	if !b.opts.Tray {
		fmt.Printf("键鼠切换 %s，紧急交还 Ctrl+Shift+Esc\n", b.KBMHotkey())
		if msg := b.State().KBMError; msg != "" {
			fmt.Fprintln(os.Stderr, msg)
		}
	}
}
