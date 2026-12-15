package bridge

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"xbox-audio-bridge/internal/audio"
	"xbox-audio-bridge/internal/rtc"
	"xbox-audio-bridge/internal/transport"
	"xbox-audio-bridge/internal/xhome"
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
		b.state.LastError = err.Error()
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
	detach := context.AfterFunc(parent, b.Stop)
	defer detach()
	defer b.Stop()
	b.openInput()
	defer b.closeInput()
	for b.ctx.Err() == nil && parent.Err() == nil {
		attempt, cancel := context.WithCancel(b.ctx)
		b.mu.Lock()
		b.attemptCancel = cancel
		b.mu.Unlock()

		// Manual reconnect cancels the whole attempt, including backoff or
		// the wait for login. Resolve credentials and console again on retry.
		b.status(Connecting, nil)
		err := b.runConnection(attempt)
		if attempt.Err() == nil {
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
		cancel()
	}
	b.status(Disconnected, nil)
	fmt.Println("Stopped.")
	return nil
}

func (b *Controller) runConnection(ctx context.Context) error {
	conn, err := b.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.service.HTTP.CloseIdleConnections()
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err = b.session(ctx, conn)
		if ctx.Err() != nil || !b.opts.Reconnect || isConsoleEnded(err) || transport.IsStatus(err, 400) || transport.IsStatus(err, 401) || transport.IsStatus(err, 403) {
			return err
		}
		if time.Since(start) > 2*time.Minute {
			delay = time.Second
		}
		fmt.Fprintf(os.Stderr, "%v. Reconnecting in %s...\n", err, delay)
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
	b.state.Console, b.state.OutputName = conn.console.Name, device.Name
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
	if err != nil {
		return err
	}
	defer cleanup(session)
	setup, stopSetup := context.WithTimeout(ctx, 2*time.Minute)
	defer stopSetup()
	if err = session.Provision(setup, conn.transfer, func(state string) { b.log("xHome: %s", state) }); err != nil {
		return err
	}
	ring := audio.NewRing(b.opts.Buffer, &b.levels)
	peer, err := rtc.New(ring, b.log)
	if err != nil {
		return err
	}
	defer peer.Close()
	if err = peer.Connect(setup, session); err != nil {
		return err
	}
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
		if b.state.KBMError == errWaitForConsole.Error() {
			b.state.KBMError = ""
		}
		b.mu.Unlock()
		b.notify()
		b.micLoop(live, peer)
	}()
	defer func() {
		stop()
		b.dropInput()
		<-micDone
		b.mu.Lock()
		b.counters = nil
		b.micCancel = nil
		b.state.Status = Disconnected
		b.mu.Unlock()
		b.notify()
		<-played
		<-kept
	}()
	return b.monitor(live, peer, ring, played, kept)
}

func cleanup(s *xhome.Session) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := s.Delete(ctx)
	if err != nil && ctx.Err() == nil {
		err = s.Delete(ctx)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Warning: could not close xHome session:", err)
	}
}

func (b *Controller) keepalive(ctx context.Context, s *xhome.Session) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := s.Keepalive(ctx); err != nil {
				if errors.Is(err, xhome.ErrSessionEnded) {
					return err
				}
				failures++
				if failures >= 2 {
					return fmt.Errorf("keepalive: %w", err)
				}
				b.log("keepalive: %v", err)
			} else {
				failures = 0
				b.log("keepalive OK")
			}
		}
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
