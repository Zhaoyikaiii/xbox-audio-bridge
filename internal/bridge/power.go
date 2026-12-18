package bridge

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	valid := b.state.Status == Connected && b.sleepRequest != nil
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
	if wake {
		b.attemptCancel()
	} else {
		b.sleepRequest <- id
	}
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
	// Only the credential rotation must be serialized with the stream.
	// Let keepalives proceed while waiting for the console to power down.
	b.refreshMu.Lock()
	reader, err := (xal.Client{HTTP: client, Store: store}).NewConsoleReader(ctx)
	b.refreshMu.Unlock()
	if err != nil {
		return &xal.PowerError{Stage: "auth", Err: err}
	}
	request, cancel := context.WithTimeout(ctx, 35*time.Second)
	err = reader.Power(request, id, wake)
	cancel()
	if wake || !errors.Is(err, xal.ErrStillOn) || ctx.Err() != nil {
		return err
	}
	return b.tryPowerMenu(ctx, id, reader.WaitForStandby, err)
}

type menuController interface {
	TurnOffFromMenu(context.Context, func(string)) error
}

// Only a verified On result for the same active peer permits the fallback.
// Never compete with an active key/mouse session for controller 0.
func (b *Controller) tryPowerMenu(ctx context.Context, id string, confirm func(context.Context, string) error, prior error) error {
	b.input.mu.Lock()
	peer, ok := b.input.peer.(menuController)
	inUse := b.input.sender != nil || b.input.recording
	b.input.mu.Unlock()
	s := b.State()
	if !b.opts.Tray || s.Status != Suspending || s.ConsoleID != id || !errors.Is(prior, xal.ErrStillOn) || ctx.Err() != nil {
		return prior
	}
	if peer != nil && ok && !inUse {
		b.opts.diagnostic("power menu begin remote=%q", result(prior))
		report := func(step string) { b.opts.diagnostic("power menu step=%s", step) }
		if err := peer.TurnOffFromMenu(ctx, report); err != nil {
			b.opts.diagnostic("power menu stopped result=%q", result(err))
			return prior
		}
	} else {
		b.mu.Lock()
		live := b.counters != nil
		b.mu.Unlock()
		if live || inUse {
			return prior
		}
	}

	// Power reporting can lag behind an Xbox-initiated disconnect by
	// more than a minute. Keep the tray responsive and do not wake it.
	b.mu.Lock()
	b.state.ConfirmingPower = true
	b.mu.Unlock()
	b.notify()
	b.opts.diagnostic("power verification begin")
	err := confirm(ctx, id)
	b.mu.Lock()
	b.state.ConfirmingPower = false
	b.mu.Unlock()
	if err != nil {
		return &xal.PowerError{Stage: "state", Err: err}
	}
	return nil
}

type powerCommand func(context.Context, string, bool) error

func (b *Controller) executePower(ctx context.Context, power powerCommand, id string, wake bool) error {
	limit := 35 * time.Second
	if !wake {
		limit = 3 * time.Minute
	}
	command, finish := context.WithTimeout(ctx, limit)
	defer finish()
	start := time.Now()
	err := power(command, id, wake)
	stage := "complete"
	var failure *xal.PowerError
	if errors.As(err, &failure) {
		stage = failure.Stage
	} else if err != nil {
		stage = "setup"
	}
	b.opts.diagnostic("console power wake=%t stage=%s result=%q still_on=%t elapsed_ms=%d", wake, stage, result(err), errors.Is(err, xal.ErrStillOn), time.Since(start).Milliseconds())
	return err
}

// A failed sleep must not tear down a working stream. If the peer exits
// during verification, wait for the result and keep auto-reconnect paused.
func (b *Controller) connectWithSleep(ctx context.Context, connect func(context.Context) error, power powerCommand) (err error, sleep bool) {
	if !b.opts.Tray {
		return connect(ctx), false
	}
	stream, stop := context.WithCancel(ctx)
	defer stop()
	requests := make(chan string, 1)
	b.mu.Lock()
	b.sleepRequest = requests
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.sleepRequest = nil
		b.mu.Unlock()
	}()
	ended := make(chan error, 1)
	go func() { ended <- connect(stream) }()
	for {
		select {
		case err := <-ended:
			// A request accepted just before transport shutdown belongs
			// only to this attempt, never to a subsequent connection.
			b.mu.Lock()
			b.sleepRequest = nil
			b.mu.Unlock()
			select {
			case id := <-requests:
				if ctx.Err() == nil {
					return b.executePower(ctx, power, id, false), true
				}
			default:
			}
			return err, false
		case id := <-requests:
			if ctx.Err() != nil {
				<-ended
				return ctx.Err(), false
			}
			err := b.executePower(ctx, power, id, false)
			b.mu.Lock()
			if err != nil && ctx.Err() == nil && b.counters != nil && b.state.Status == Suspending {
				b.state.Status = Connected
				b.state.LastError = powerMessage(Suspending, err).Error()
				b.mu.Unlock()
				b.notify()
				continue
			}
			b.mu.Unlock()
			stop()
			<-ended
			return err, true
		}
	}
}

func powerMessage(action Status, err error) error {
	label := "睡眠"
	if action == Waking {
		label = "唤醒"
	}
	var status *transport.StatusError
	var failure *xal.PowerError
	if errors.As(err, &status) && errors.As(err, &failure) {
		step := map[string]string{"auth": "授权", "command": "提交", "operation": "结果查询", "state": "状态查询"}[failure.Stage]
		if errors.Is(err, xal.ErrStillOn) {
			return fmt.Errorf("HTTP %d · 主机仍开机", status.Code)
		}
		return fmt.Errorf("HTTP %d · %s%s失败", status.Code, label, step)
	}
	switch {
	case errors.Is(err, xal.ErrStillOn):
		return errors.New("睡眠未生效，主机仍开机")
	case errors.Is(err, xal.ErrRemoteDisabled):
		return errors.New("请检查 Xbox 远程功能和配对")
	case errors.Is(err, xal.ErrPowerUnknown), errors.Is(err, context.DeadlineExceeded):
		if action == Suspending {
			return errors.New("睡眠结果未确认，请检查主机")
		}
		return fmt.Errorf("%s结果未确认，请检查主机", label)
	case errors.As(err, &status):
		return fmt.Errorf("HTTP %d · %s请求失败", status.Code, label)
	case errors.Is(err, xal.ErrPowerRejected):
		return fmt.Errorf("Xbox 拒绝了%s请求", label)
	default:
		return fmt.Errorf("%s请求失败，请检查网络和登录", label)
	}
}
