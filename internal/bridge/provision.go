package bridge

import (
	"context"
	"errors"
	"strings"
	"time"

	"xboxpipe/internal/xhome"
)

var (
	errProvisionStalled  = errors.New("stream provisioning stalled")
	errStreamUnavailable = errors.New("串流未就绪，请点右上角重连")
)

// prepareStream owns each session until it is ready. A play request can wake
// the console, so never replace a stalled session without a fresh power check.
func (b *Controller) prepareStream(ctx context.Context, conn *connection) (*xhome.Session, error) {
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Allow an in-flight request to return its session path for cleanup
		// even if the user cancels while the service is creating it.
		play, finish := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		session, err := conn.service.Start(play, conn.console.ID)
		finish()
		b.opts.diagnostic("session start result=%q attempt=%d", result(err), attempt)
		if err != nil {
			if attempt > 1 && !rejected(err) {
				return nil, errStreamUnavailable
			}
			return nil, err
		}
		start := time.Now()
		err = b.provision(ctx, session, conn, attempt)
		if err == nil {
			return session, nil
		}
		b.opts.diagnostic("provision result=%q elapsed_ms=%d", result(err), time.Since(start).Milliseconds())
		cleanupErr := b.cleanup(session)
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
		if !b.opts.Tray || rejected(err) {
			return nil, err
		}
		if attempt > 1 || cleanupErr != nil || ctx.Err() != nil {
			return nil, errStreamUnavailable
		}
		if !errors.Is(err, errProvisionStalled) && !errors.Is(err, xhome.ErrProvisionFailed) && !errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if !b.opts.Reconnect {
			return nil, errStreamUnavailable
		}
		// Do not select another console if the original one has gone away.
		b.status(CheckingPower, nil)
		check, cancel := context.WithTimeout(ctx, 8*time.Second)
		list, err := conn.service.Consoles(check)
		cancel()
		confirmed := false
		for _, c := range list {
			if err == nil && strings.EqualFold(c.ID, conn.console.ID) && strings.EqualFold(c.Power, "On") {
				confirmed = true
				conn.console.Power = c.Power
				break
			}
		}
		b.opts.diagnostic("provision retry power check result=%q on=%t", result(err), confirmed)
		if !confirmed {
			return nil, errStreamUnavailable
		}
		b.status(Reconnecting, nil)
	}
}

func (b *Controller) provision(ctx context.Context, session *xhome.Session, conn *connection, attempt int) error {
	fastRetry := attempt == 1 && b.opts.Reconnect && strings.EqualFold(conn.console.Power, "On")
	var previous string
	var since time.Time
	var shown time.Duration
	return session.Provision(ctx, conn.transfer, func(state string) error {
		changed := previous != state
		if changed {
			previous, since = state, time.Now()
			b.log("xHome: %s", state)
			switch state {
			case "WaitingForServer", "WaitingForResources", "Provisioning", "ReadyToConnect", "Provisioned", "Failed", "Error":
				b.opts.diagnostic("provision state=%s", state)
			default:
				b.opts.diagnostic("provision state=other")
			}
		}
		if !b.opts.Tray || state == "Provisioned" || state == "Failed" || state == "Error" {
			return nil
		}
		wait := time.Since(since).Truncate(time.Second)
		// Give cold boots, queued sessions and the second attempt the full
		// setup budget. An awake console normally provisions in a few seconds.
		if fastRetry && state == "Provisioning" && wait >= 20*time.Second {
			return errProvisionStalled
		}
		if changed || wait != shown {
			shown = wait
			b.mu.Lock()
			b.state.Status = Preparing
			if attempt > 1 {
				b.state.Status = Reconnecting
			}
			b.state.StreamWait = wait
			b.state.ConsoleStatus.Power = conn.console.Power
			b.mu.Unlock()
			b.notify()
		}
		return nil
	})
}
