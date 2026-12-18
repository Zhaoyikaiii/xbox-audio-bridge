package bridge

import (
	"context"
	"time"

	"xboxpipe/internal/xal"
)

func (b *Controller) SetPanelOpen(open bool) {
	b.mu.Lock()
	b.panelOpen = open
	if !open && b.state.Status == Connected {
		// A failed sleep can leave the current stream intact. Restore the
		// normal latency and storage header the next time the panel opens.
		b.state.LastError = ""
	}
	b.mu.Unlock()
	signal(b.panelWake)
}

// Only the connected session owns this worker. A panel reopen within the
// refresh interval reuses the last reading, even when a request failed.
func (b *Controller) watchConsole(ctx context.Context, read func(context.Context) (xal.ConsoleStatus, error)) {
	const interval = 30 * time.Second
	for ctx.Err() == nil {
		b.mu.Lock()
		open, checked := b.panelOpen, b.state.StatusChecked
		b.mu.Unlock()
		var refresh <-chan time.Time
		if open {
			if wait := time.Until(checked.Add(interval)); wait > 0 {
				refresh = time.After(wait)
			} else {
				request, cancel := context.WithTimeout(ctx, 12*time.Second)
				s, err := read(request)
				cancel()
				b.mu.Lock()
				if ctx.Err() != nil || (b.state.Status != Connected && b.state.Status != Suspending) {
					b.mu.Unlock()
					return
				}
				b.state.ConsoleStatus, b.state.StatusChecked = s, time.Now()
				b.state.StatusUnavailable = err != nil
				b.mu.Unlock()
				b.opts.diagnostic("console status result=%q", result(err))
				b.notify()
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-b.panelWake:
		case <-refresh:
		}
	}
}
