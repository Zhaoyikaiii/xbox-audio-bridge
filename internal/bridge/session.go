package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"xboxpipe/internal/audio"
	"xboxpipe/internal/rtc"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xal"
	"xboxpipe/internal/xhome"
)

func (b *Controller) log(format string, args ...any) {
	if b.opts.Verbose {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
}

func (b *Controller) status(s Status, err error) {
	b.mu.Lock()
	b.state.Status = s
	b.state.LastError = ""
	if err != nil {
		b.state.LastError = trayError(err)
	}
	b.mu.Unlock()
	b.notify()
}

func isConsoleEnded(err error) bool {
	return errors.Is(err, rtc.ErrConsoleDisconnected) || errors.Is(err, xhome.ErrSessionEnded)
}

// Run owns one session at a time. Finish DELETE before manual or automatic
// reconnect. The tray stays available after a login error for manual retry.
func (b *Controller) Run(parent context.Context) error {
	b.opts.diagnostic("start reconnect=%t", b.opts.Reconnect)
	defer b.opts.diagnostic("stop")
	if b.opts.MicSet || b.opts.VolumeSet {
		b.scheduleAudioSave()
	}
	detach := context.AfterFunc(parent, b.Stop)
	defer detach()
	defer b.Stop()
	b.openInput()
	defer b.closeInput()
	// Starting a Remote Play session can wake a sleeping Xbox on its own.
	// Keep local tray controls available until the user requests a connection.
	if b.opts.Tray {
		b.opts.diagnostic("tray idle")
		b.notify()
		select {
		case <-b.ctx.Done():
			return nil
		case <-b.startRequest:
		}
	}
	return b.runAttempts(parent, b.runConnection, b.consolePower)
}

func (b *Controller) runAttempts(parent context.Context, connect func(context.Context) error, power powerCommand) error {
	for b.ctx.Err() == nil && parent.Err() == nil {
		attempt, cancel := context.WithCancel(b.ctx)
		b.mu.Lock()
		b.attemptCancel = cancel
		action, id := b.state.Status, b.state.ConsoleID
		b.mu.Unlock()

		if action == Waking {
			err := b.executePower(attempt, power, id, true)
			if attempt.Err() != nil {
				cancel()
				break
			}
			if err != nil {
				b.status(PowerFailed, powerMessage(Waking, err))
				<-attempt.Done()
				cancel()
				continue
			}
		}

		b.status(Connecting, nil)
		b.opts.diagnostic("connecting")
		err, sleep := b.connectWithSleep(attempt, connect, power)
		if sleep && attempt.Err() == nil {
			if err != nil {
				b.status(PowerFailed, powerMessage(Suspending, err))
			} else {
				b.status(Paused, nil)
			}
			<-attempt.Done()
			cancel()
			continue
		}
		if attempt.Err() == nil {
			b.opts.diagnostic("disconnected result=%q", result(err))
			if isConsoleEnded(err) {
				b.status(Disconnected, nil)
				if !b.opts.Tray {
					cancel()
					fmt.Println("Xbox 主机已主动断开连接。")
					return nil
				}
				<-attempt.Done()
			} else {
				b.status(Error, err)
				if !b.opts.Tray {
					cancel()
					return err
				}
				<-attempt.Done()
			}
		}
		if b.ctx.Err() == nil {
			b.opts.diagnostic("manual session change")
		}
		cancel()
	}
	b.status(Disconnected, nil)
	fmt.Println("Stopped.")
	return nil
}

func rejected(err error) bool {
	return transport.IsStatus(err, 400) || transport.IsStatus(err, 401) || transport.IsStatus(err, 403)
}

// A stale session may be rejected even after the normal 401 token refresh.
// Allow one fresh connection until a keepalive succeeds on the new session.
func (b *Controller) retrySession(err error, renewed bool) (retry, resolve bool) {
	if !b.opts.Reconnect || isConsoleEnded(err) {
		return false, false
	}
	if !rejected(err) {
		return true, false
	}
	var keep *keepaliveError
	if !errors.As(err, &keep) || errors.Is(err, xhome.ErrCredentials) || (renewed && !keep.hadSuccess) {
		return false, false
	}
	return true, true
}

func (b *Controller) runConnection(ctx context.Context) error {
	var conn *connection
	closeConn := func() {
		if conn != nil {
			conn.service.HTTP.CloseIdleConnections()
			conn = nil
		}
	}
	defer closeConn()
	delay := time.Second
	renewed := false
	for ctx.Err() == nil {
		if conn == nil {
			var err error
			conn, err = b.connect(ctx)
			b.opts.diagnostic("resolve console result=%q", result(err))
			if err != nil {
				return err
			}
		}
		start := time.Now()
		err := b.session(ctx, conn)
		retry, resolve := b.retrySession(err, renewed)
		if ctx.Err() != nil || !retry || b.State().Status == Suspending {
			return err
		}
		if resolve {
			renewed = true
			closeConn()
		}
		if time.Since(start) > 2*time.Minute {
			delay = time.Second
		}
		fmt.Fprintf(os.Stderr, "%v. Reconnecting in %s...\n", err, delay)
		b.opts.diagnostic("reconnect delay=%s resolve=%t result=%q", delay, resolve, result(err))
		b.status(Reconnecting, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay = min(30*time.Second, delay*2)
		b.status(Connecting, nil)
	}
	return ctx.Err()
}

// Only one consumer may own ring.gain. Join the old renderer before the
// new endpoint starts. Switching devices leaves the remote session intact.
func (b *Controller) play(ctx context.Context, ring *audio.Ring) error {
	for ctx.Err() == nil {
		select {
		case <-b.outputWake:
		default:
		}
		ds, err := audio.Devices()
		if err != nil {
			return err
		}
		d, err := audio.Select(ds, b.OutputDevice())
		if err != nil {
			return err
		}
		render, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- audio.Play(render, d, ring, func(info string) { b.log("Audio output: %s", info) }) }()
		select {
		case <-b.outputWake:
			cancel()
			<-done
		case err := <-done:
			cancel()
			return err
		}
	}
	return ctx.Err()
}

func (b *Controller) session(ctx context.Context, conn *connection) error {
	ds, err := audio.Devices()
	if err != nil {
		return err
	}
	device, err := audio.Select(ds, b.OutputDevice())
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.state.Console, b.state.ConsoleID, b.state.OutputName = conn.console.Name, conn.console.ID, device.Name
	b.mu.Unlock()
	b.notify()
	fmt.Printf("Connecting %s -> %s (PCM cap %d ms)\n", conn.console.Name, device.Name, b.opts.Buffer)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Once play is submitted, allow the bounded HTTP call to return its
	// session path even if Ctrl+C arrives. Cleanup needs that path.
	play, finishPlay := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	session, err := conn.service.Start(play, conn.console.ID)
	finishPlay()
	b.opts.diagnostic("session start result=%q", result(err))
	if err != nil {
		return err
	}
	defer b.cleanup(session)
	setup, stopSetup := context.WithTimeout(ctx, 2*time.Minute)
	defer stopSetup()
	if err = session.Provision(setup, conn.transfer, func(state string) {
		b.log("xHome: %s", state)
		switch state {
		case "WaitingForServer", "Provisioning", "ReadyToConnect", "Provisioned", "Failed", "Error":
			b.opts.diagnostic("provision state=%s", state)
		default:
			b.opts.diagnostic("provision state=other")
		}
	}); err != nil {
		b.opts.diagnostic("provision result=%q", result(err))
		return err
	}
	ring := audio.NewRing(b.opts.Buffer, &b.levels)
	peer, err := rtc.New(ring, b.log)
	if err != nil {
		return err
	}
	defer peer.Close()
	if err = peer.Connect(setup, session); err != nil {
		b.opts.diagnostic("peer setup result=%q", result(err))
		return err
	}
	b.opts.diagnostic("peer setup result=ok")
	stopSetup()
	live, stop := context.WithCancel(ctx)
	b.setInputPeer(peer)
	played := make(chan error, 1)
	kept := make(chan error, 1)
	go func() {
		played <- b.play(live, ring)
		close(played)
	}()
	go func() {
		kept <- b.keepalive(live, session)
		close(kept)
	}()
	micDone := make(chan struct{})
	go func() {
		defer close(micDone)
		select {
		case <-live.Done():
			return
		case <-peer.Connected:
		}
		b.mu.Lock()
		b.counters = &peer.Stats
		b.state.Status = Connected
		b.state.LastError = ""
		if b.state.KBMError == errWaitForConsole.Error() {
			b.state.KBMError = ""
		}
		b.mu.Unlock()
		b.notify()
		b.opts.diagnostic("connected")
		if b.opts.Tray && conn.readStatus != nil {
			done := make(chan struct{})
			go func() {
				defer close(done)
				b.watchConsole(live, conn.readStatus)
			}()
			defer func() { <-done }()
		}
		b.micLoop(live, peer)
	}()
	defer func() {
		stop()
		b.dropInput()
		<-micDone
		b.mu.Lock()
		b.counters = nil
		b.state.NetworkRTT = 0
		b.state.LastError = ""
		b.state.ConsoleStatus = xal.ConsoleStatus{}
		b.state.StatusChecked = time.Time{}
		b.state.StatusUnavailable = false
		b.micCancel = nil
		if b.state.Status != Suspending {
			b.state.Status = Disconnected
		}
		b.mu.Unlock()
		b.notify()
		<-played
		<-kept
	}()
	err = b.monitor(live, peer, ring, played, kept)
	b.opts.diagnostic("stream ended result=%q decoded=%d lost=%d", result(err), peer.Stats.Decoded.Load(), peer.Stats.Lost.Load())
	return err
}

func (b *Controller) cleanup(s *xhome.Session) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := s.Delete(ctx)
	if err != nil && ctx.Err() == nil {
		b.opts.diagnostic("session delete retry result=%q", result(err))
		err = s.Delete(ctx)
	}
	b.opts.diagnostic("session delete result=%q", result(err))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Warning: could not close xHome session:", err)
	}
}

type keepaliveError struct {
	cause      error
	hadSuccess bool
}

func (e *keepaliveError) Error() string { return "keepalive: " + e.cause.Error() }
func (e *keepaliveError) Unwrap() error { return e.cause }

func (b *Controller) keepalive(ctx context.Context, s *xhome.Session) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	failures := 0
	hadSuccess := false
	lastDecoded := b.State().Decoded
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			start := time.Now()
			err := s.Keepalive(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			decoded := b.State().Decoded
			progress := decoded > lastDecoded
			lastDecoded = decoded
			if err != nil {
				if errors.Is(err, xhome.ErrSessionEnded) {
					b.opts.diagnostic("keepalive result=%q elapsed_ms=%d", result(err), time.Since(start).Milliseconds())
					return err
				}
				// A keepalive POST can return 400 while WebRTC continues to
				// deliver audio. Keep polling without tearing down that peer.
				// monitor independently detects stalled audio and peer failures.
				if progress && transport.IsStatus(err, http.StatusBadRequest) && !errors.Is(err, xhome.ErrCredentials) {
					b.opts.diagnostic("keepalive result=%q audio_progress=true decoded=%d elapsed_ms=%d", result(err), decoded, time.Since(start).Milliseconds())
					failures = 0
					continue
				}
				failures++
				b.opts.diagnostic("keepalive result=%q failures=%d elapsed_ms=%d", result(err), failures, time.Since(start).Milliseconds())
				if failures >= 2 {
					return &keepaliveError{cause: err, hadSuccess: hadSuccess}
				}
				b.log("keepalive: %v", err)
			} else {
				b.opts.diagnostic("keepalive result=ok previous_failures=%d elapsed_ms=%d", failures, time.Since(start).Milliseconds())
				hadSuccess = true
				failures = 0
				b.log("keepalive OK")
			}
		}
	}
}

func (b *Controller) updateNetworkRTT(rtt time.Duration) {
	b.mu.Lock()
	refresh := b.panelOpen || (b.state.NetworkRTT != rtt && b.state.KBMActive && b.state.KBMHUD)
	b.state.NetworkRTT = rtt
	b.mu.Unlock()
	if refresh {
		b.notify()
	}
}

func (b *Controller) monitor(ctx context.Context, p *rtc.Peer, ring *audio.Ring, played, kept <-chan error) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	last, progress := time.Now(), time.Now()
	var prevPackets, decoded uint64
	report := func() {
		now := time.Now()
		s := &p.Stats
		buf := ring.Stats()
		packets := s.Audio.Load()
		fmt.Printf("Audio %.1f pkt/s | lost %d late %d invalid %d | PCM %.1f ms dropped %d frames underruns %d | video %d pkt %.1f MiB | ICE %s | mic live=%v sent=%d error=%q\n",
			float64(packets-prevPackets)/now.Sub(last).Seconds(), s.Lost.Load(), s.Late.Load(), s.Invalid.Load(), buf.BufferedMS, buf.DroppedFrames, buf.Underruns, s.Video.Load(), float64(s.VideoBytes.Load())/(1<<20), p.Pair(), s.MicActive.Load(), s.MicPacketsSent.Load(), s.LastMicError())
		prevPackets, last = packets, now
		fmt.Printf("KBM active=%v sent=%d hotkey=%s\n", b.KBMEnabled(), s.GamepadPacketsSent.Load(), b.KBMHotkey())
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-p.Errors:
			return err
		case <-p.InputLost:
			b.updateNetworkRTT(0)
			if b.KBMEnabled() {
				b.SetKBMEnabled(false)
			}
		case err := <-played:
			if err == nil {
				return ctx.Err()
			}
			return fmt.Errorf("audio output: %w", err)
		case err := <-kept:
			return err
		case <-b.statsKey:
			report()
		case now := <-ticker.C:
			if b.opts.Tray {
				b.updateNetworkRTT(p.NetworkRTT())
			}
			n := p.Stats.Decoded.Load()
			if n != decoded {
				if decoded == 0 {
					fmt.Printf("Playing 48 kHz stereo. ICE %s\n", p.Pair())
				}
				decoded, progress = n, now
			} else if decoded == 0 && now.Sub(progress) > 25*time.Second {
				return errors.New("no decoded audio in 25s, check Xbox Remote Play and LAN UDP")
			} else if decoded != 0 && now.Sub(progress) > 12*time.Second {
				return errors.New("Xbox audio stopped")
			}
			if b.opts.Stats && now.Sub(last) >= 4900*time.Millisecond {
				report()
			}
		}
	}
}
