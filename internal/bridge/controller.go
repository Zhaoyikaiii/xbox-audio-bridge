// Package bridge owns the lifetime of a remote session and its local devices.
// All UI callbacks run outside the controller lock, never on the RTP path.
package bridge

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"xboxpipe/internal/audio"
	"xboxpipe/internal/config"
	"xboxpipe/internal/kbm"
	"xboxpipe/internal/rtc"
	"xboxpipe/internal/xal"
)

type Options struct {
	Diagnostics                          *log.Logger
	Hotkey, KBMMode, XboxKeyMap          string
	KBMHUDSet, KBMHUD                    bool
	MouseSensitivity                     float64
	Console, Device, MicDevice, Proxy    string
	Volume                               float64
	VolumeSet, MicSet                    bool
	Buffer                               int
	Mic, Stats, Verbose, Reconnect, Tray bool
}

func Parse(args []string, tray bool) (Options, error) {
	o := Options{Tray: tray}
	name := "run"
	if tray {
		name = "tray"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&o.Console, "console", "", "console ID or exact name")
	fs.StringVar(&o.Device, "device", "", "output name or 1-based index (default system device)")
	fs.StringVar(&o.MicDevice, "mic-device", "", "microphone name or 1-based index (default system device)")
	fs.StringVar(&o.Proxy, "proxy", "", "HTTP(S) or SOCKS5 proxy URL, defaults to environment")
	if keyboardMouseAvailable {
		fs.StringVar(&o.Hotkey, "hotkey", "", "save global keyboard/mouse toggle (default Ctrl+Alt+X)")
		fs.StringVar(&o.KBMMode, "kbm-mode", "", "save keyboard/mouse mode: native (default) or gamepad")
		fs.StringVar(&o.XboxKeyMap, "xbox-keymap", "", "auto, windows, swap, ctrl or WindowsKey=XboxKey pairs")
		fs.BoolVar(&o.KBMHUD, "kbm-hud", true, "show the tray HUD during capture and after global audio shortcuts")
		fs.Float64Var(&o.MouseSensitivity, "mouse-sens", 0, "save mouse sensitivity (0.2-3.0, default 1.0)")
	}
	fs.IntVar(&o.Buffer, "buffer-ms", 30, "PCM queue cap in milliseconds (10-250)")
	fs.Float64Var(&o.Volume, "volume", 1, "gain from 0 to 2")
	fs.BoolVar(&o.Mic, "mic", false, "set and remember microphone state (initially off)")
	fs.BoolVar(&o.Stats, "stats", false, "print statistics every five seconds")
	fs.BoolVar(&o.Verbose, "verbose", false, "log session and channel progress")
	fs.BoolVar(&o.Reconnect, "reconnect", true, "retry dropped sessions with backoff")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.Volume < 0 || o.Volume > 2 || math.IsNaN(o.Volume) || o.Buffer < 10 || o.Buffer > 250 {
		return o, errors.New("--volume must be 0..2 and --buffer-ms must be 10..250")
	}
	var parseErr error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "volume":
			o.VolumeSet = true
		case "mic":
			o.MicSet = true
		case "xbox-keymap":
			o.XboxKeyMap = strings.ToLower(strings.TrimSpace(o.XboxKeyMap))
			if o.XboxKeyMap == "" {
				o.XboxKeyMap = "auto"
			}
			if _, err := kbm.ParseKeyMap(o.XboxKeyMap, false); err != nil {
				parseErr = err
			}
		case "hotkey":
			h, err := kbm.ParseHotkey(o.Hotkey)
			if err != nil {
				parseErr = fmt.Errorf("--hotkey: %w", err)
			}
			o.Hotkey = h.String()
		case "kbm-mode":
			switch o.KBMMode {
			case config.KBMModeNative, config.KBMModeGamepad:
			default:
				parseErr = fmt.Errorf("--kbm-mode must be %q or %q", config.KBMModeNative, config.KBMModeGamepad)
			}
		case "kbm-hud":
			o.KBMHUDSet = true
		case "mouse-sens":
			if math.IsNaN(o.MouseSensitivity) || math.IsInf(o.MouseSensitivity, 0) {
				parseErr = errors.New("invalid --mouse-sens")
			}
			o.MouseSensitivity = config.ClampSensitivity(o.MouseSensitivity)
		}
	})
	return o, parseErr
}

type Status string

const (
	Idle          Status = "待连接"
	Connecting    Status = "连接中"
	Preparing     Status = "准备串流中"
	CheckingPower Status = "正在确认主机状态"
	Negotiating   Status = "正在建立音视频连接"
	Connected     Status = "已连接"
	Reconnecting  Status = "重连中"
	Error         Status = "连接失败"
	Disconnected  Status = "已断开"
	Suspending    Status = "休眠中"
	Paused        Status = "已暂停"
	Waking        Status = "唤醒中"
	PowerFailed   Status = "操作失败"
)

type State struct {
	KBMEnabled, KBMActive, KBMHUD               bool
	Hotkeys                                     kbm.Hotkeys
	HotkeyUnavailable                           [kbm.ControlCount]bool
	LastAudioShortcut                           time.Time
	KBMMode, KBMError                           string
	XboxKeyMap                                  string
	CtrlCapsSwapped                             bool
	MouseSensitivity                            float64
	GamepadPacketsSent                          uint64
	Status                                      Status
	Console, OutputName, LastError, MicError    string
	ConsoleID                                   string
	ConsoleStatus                               xal.ConsoleStatus
	StatusChecked                               time.Time
	StatusUnavailable, ConfirmingPower          bool
	MicActive, MicEnabled, Muted                bool
	Volume                                      float64
	NetworkRTT                                  time.Duration
	StreamWait                                  time.Duration
	MicPacketsSent, AudioPackets, Lost, Decoded uint64
}

type Controller struct {
	input                         inputControl
	onKBMStart                    func()
	refreshMu                     sync.Mutex
	startRequest                  chan struct{}
	sleepRequest                  chan string
	opts                          Options
	levels                        audio.Levels
	ctx                           context.Context
	stop                          context.CancelFunc
	mu                            sync.Mutex
	state                         State
	counters                      *rtc.Counters
	output, micDevice             string
	onChange                      func()
	attemptCancel, micCancel      context.CancelFunc
	outputWake, micWake, statsKey chan struct{}
	panelOpen                     bool
	panelWake                     chan struct{}
	micRevision                   uint64
	audioSaveMu                   sync.Mutex
	audioSave                     *time.Timer
}

func New(o Options) *Controller {
	ctx, stop := context.WithCancel(context.Background())
	b := &Controller{opts: o, ctx: ctx, stop: stop, output: o.Device, micDevice: o.MicDevice,
		state:      State{Status: Disconnected, Console: o.Console},
		outputWake: make(chan struct{}, 1), micWake: make(chan struct{}, 1), statsKey: make(chan struct{}, 1), panelWake: make(chan struct{}, 1)}
	if o.Tray {
		b.state.Status = Idle
		// Keep an early click even if the input devices are still opening.
		b.startRequest = make(chan struct{}, 1)
	}
	b.loadPreferences()
	return b
}

func (b *Controller) OnChange(fn func()) { b.mu.Lock(); b.onChange = fn; b.mu.Unlock() }
func (b *Controller) notify() {
	b.mu.Lock()
	f := b.onChange
	b.mu.Unlock()
	if f != nil {
		f()
	}
}
func (b *Controller) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.state
	s.Volume, s.Muted = b.Volume(), b.Muted()
	if c := b.counters; c != nil {
		s.MicActive = c.MicActive.Load()
		s.MicPacketsSent = c.MicPacketsSent.Load()
		s.GamepadPacketsSent = c.GamepadPacketsSent.Load()
		s.AudioPackets, s.Lost, s.Decoded = c.Audio.Load(), c.Lost.Load(), c.Decoded.Load()
	}
	return s
}
func (b *Controller) Volume() float64 { return float64(b.levels.Volume()) }
func (b *Controller) SetVolume(v float64) {
	if math.IsNaN(v) {
		return
	}
	b.levels.Set(float32(v))
	b.scheduleAudioSave()
	b.notify()
}
func (b *Controller) Muted() bool { return b.levels.Muted() }
func (b *Controller) SetMuted(m bool) {
	b.levels.SetMuted(m)
	b.scheduleAudioSave()
	b.notify()
}

// Coalesce slider drags and key repeats. Stop flushes any pending change
// before the process exits, even when the tray is disconnected.
func (b *Controller) scheduleAudioSave() {
	b.audioSaveMu.Lock()
	defer b.audioSaveMu.Unlock()
	if b.ctx.Err() != nil {
		return
	}
	const delay = 250 * time.Millisecond
	if b.audioSave == nil {
		b.audioSave = time.AfterFunc(delay, b.flushAudio)
	} else {
		b.audioSave.Reset(delay)
	}
}

func (b *Controller) flushAudio() {
	b.audioSaveMu.Lock()
	defer b.audioSaveMu.Unlock()
	if b.audioSave == nil {
		return
	}
	b.audioSave.Stop()
	b.audioSave = nil
	state := b.State()
	err := config.UpdateSettings(func(s *config.Settings) {
		s.Volume = math.Round(state.Volume*1e6) / 1e6
		s.Muted, s.MicEnabled = state.Muted, state.MicEnabled
	})
	if err != nil {
		b.opts.diagnostic("audio settings save failed")
		fmt.Fprintln(os.Stderr, "Could not save audio settings:", err)
	}
}

func (b *Controller) MicEnabled() bool     { b.mu.Lock(); defer b.mu.Unlock(); return b.state.MicEnabled }
func (b *Controller) OutputDevice() string { b.mu.Lock(); defer b.mu.Unlock(); return b.output }
func (b *Controller) MicDevice() string    { b.mu.Lock(); defer b.mu.Unlock(); return b.micDevice }

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (b *Controller) Report() { signal(b.statsKey) }
func (b *Controller) Stop() {
	b.stop()
	b.dropInput()
	b.flushAudio()
}
func (b *Controller) Reconnect() {
	b.dropInput()
	b.mu.Lock()
	if b.state.Status == Idle {
		signal(b.startRequest)
	} else if b.attemptCancel != nil && b.state.Status != Suspending && b.state.Status != Waking {
		b.attemptCancel()
	}
	b.mu.Unlock()
}

func (b *Controller) SetOutputDevice(name string) error {
	ds, err := audio.Devices()
	if err != nil {
		return err
	}
	d, err := audio.Select(ds, name)
	if err != nil {
		return err
	}
	if name != "" {
		name = d.ID
	}
	b.mu.Lock()
	b.output, b.state.OutputName = name, d.Name
	signal(b.outputWake)
	b.mu.Unlock()
	b.notify()
	return nil
}
func (b *Controller) SetMicDevice(name string) error {
	if name != "" {
		ds, err := audio.InputDevices()
		if err != nil {
			return err
		}
		d, err := audio.Select(ds, name)
		if err != nil {
			return err
		}
		name = d.ID
	}
	b.mu.Lock()
	b.micDevice = name
	b.changeMicLocked(b.state.MicEnabled)
	b.mu.Unlock()
	b.notify()
	return nil
}

// SetMicEnabled updates the requested setting immediately. The worker reports
// actual capture and failures separately via State and OnChange so the UI
// remains usable (including OFF) while the first chat SDP is in flight.
func (b *Controller) SetMicEnabled(enabled bool) error {
	b.mu.Lock()
	if enabled && b.ctx.Err() != nil {
		b.mu.Unlock()
		return context.Canceled
	}
	b.changeMicLocked(enabled)
	b.mu.Unlock()
	b.scheduleAudioSave()
	b.notify()
	return nil
}
func (b *Controller) changeMicLocked(enabled bool) {
	b.state.MicEnabled = enabled
	b.state.MicError = ""
	b.micRevision++
	if b.micCancel != nil {
		b.micCancel()
	}
	signal(b.micWake)
}

func (b *Controller) micLoop(ctx context.Context, p *rtc.Peer) {
	defer p.SetMicEnabled(context.Background(), false, "")
	signal(b.micWake)
	var applied uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.micWake:
			b.mu.Lock()
			setup, cancel := context.WithCancel(ctx)
			b.micCancel = cancel
			enabled, device := b.state.MicEnabled, b.micDevice
			applied = b.micRevision
			b.mu.Unlock()
			err := p.SetMicEnabled(setup, enabled, device)
			cancel()
			if err != nil && ctx.Err() == nil {
				b.micFailure(applied, err.Error())
			}
		case <-p.MicChanged:
			if msg := p.Stats.LastMicError(); msg != "" && !p.Stats.MicActive.Load() {
				b.micFailure(applied, msg)
			} else {
				if p.Stats.MicActive.Load() {
					fmt.Println("Microphone live.")
				}
				b.notify()
			}
		}
	}
}
func (b *Controller) micFailure(rev uint64, msg string) {
	b.mu.Lock()
	if b.micRevision != rev || !b.state.MicEnabled {
		b.mu.Unlock()
		return
	}
	b.state.MicError, b.state.MicEnabled = msg, false
	b.mu.Unlock()
	b.scheduleAudioSave()
	fmt.Fprintln(os.Stderr, "Microphone:", msg)
	b.notify()
}
