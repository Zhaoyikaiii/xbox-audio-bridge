package bridge

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows/registry"

	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
)

const keyboardMouseAvailable = true

func ctrlCapsSwapped() bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Keyboard Layout`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	data, _, err := key.GetBinaryValue("Scancode Map")
	return err == nil && kbm.CtrlCapsSwapped(data)
}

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
		go func() {
			for act := range d.Controls() {
				if b.ctx.Err() != nil {
					return
				}
				b.mu.Lock()
				if b.state.KBMHUD && !b.state.KBMActive {
					b.state.LastAudioShortcut = time.Now()
				}
				b.mu.Unlock()
				b.handleControl(act)
			}
		}()
		if !i.recording {
			err = b.restoreHotkeys()
		}
		state := b.State()
		save := b.opts.Hotkey != "" || b.opts.KBMMode != "" || b.opts.KBMHUDSet || b.opts.MouseSensitivity != 0 || b.opts.XboxKeyMap != ""
		if save && !state.HotkeyUnavailable[kbm.ControlToggle] {
			err = errors.Join(err, config.UpdateSettings(func(s *config.Settings) {
				s.ToggleHotkey, s.KBMMode, s.HideKBMHUD = state.Hotkeys[kbm.ControlToggle].String(), state.KBMMode, !state.KBMHUD
				s.MouseSensitivity, s.XboxKeyMap = state.MouseSensitivity, state.XboxKeyMap
			}))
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
