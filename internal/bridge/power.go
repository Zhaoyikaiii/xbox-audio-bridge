package bridge

import (
	"context"
	"errors"
	"fmt"

	"xboxpipe/internal/config"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xal"
)

func (s State) CanWake() bool {
	return s.ConsoleID != "" && (s.Status == Paused || s.Status == Disconnected || s.Status == PowerFailed || s.Status == Error)
}

// RequestPower targets the console shown when the menu opened or the hold
// began. Run owns the actual command and the next session.
func (b *Controller) RequestPower(id string, wake bool) error {
	b.mu.Lock()
	valid := b.state.Status == Connected
	action := Suspending
	if wake {
		valid = b.state.CanWake()
		action = Waking
	}
	if !b.opts.Tray || b.ctx.Err() != nil || b.attemptCancel == nil || id == "" || b.state.ConsoleID != id || !valid {
		b.mu.Unlock()
		return errors.New("主机状态已变化，请重新选择")
	}
	b.state.Status, b.state.LastError = action, ""
	b.attemptCancel()
	b.mu.Unlock()
	b.notify()
	return nil
}

func (b *Controller) consolePower(ctx context.Context, id string, wake bool) error {
	store, err := config.Default()
	if err != nil {
		return err
	}
	client, err := transport.Client(b.opts.Proxy)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	return (xal.Client{HTTP: client, Store: store}).ConsolePower(ctx, id, wake)
}

func powerMessage(action Status, err error) error {
	label := "睡眠"
	if action == Waking {
		label = "唤醒"
	}
	var status *transport.StatusError
	switch {
	case errors.Is(err, xal.ErrRemoteDisabled):
		return errors.New("请检查 Xbox 远程功能和配对")
	case errors.Is(err, xal.ErrPowerUnknown), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s结果未确认，请检查主机", label)
	case errors.As(err, &status):
		return fmt.Errorf("HTTP %d · %s请求失败", status.Code, label)
	case errors.Is(err, xal.ErrPowerRejected):
		return fmt.Errorf("Xbox 拒绝了%s请求", label)
	default:
		return fmt.Errorf("%s请求失败，请检查网络和登录", label)
	}
}
