package kbm

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"xboxpipe/internal/config"
	"xboxpipe/internal/rtc"
)

var (
	user              = windows.NewLazySystemDLL("user32.dll")
	wts               = windows.NewLazySystemDLL("wtsapi32.dll")
	registerSession   = wts.NewProc("WTSRegisterSessionNotification")
	unregisterSession = wts.NewProc("WTSUnRegisterSessionNotification")
	registerClass     = user.NewProc("RegisterClassExW")
	unregisterClass   = user.NewProc("UnregisterClassW")
	createWindow      = user.NewProc("CreateWindowExW")
	destroyWindow     = user.NewProc("DestroyWindow")
	defWindow         = user.NewProc("DefWindowProcW")
	getMessage        = user.NewProc("GetMessageW")
	dispatchMessage   = user.NewProc("DispatchMessageW")
	postQuit          = user.NewProc("PostQuitMessage")
	postMessage       = user.NewProc("PostMessageW")
	registerHotkey    = user.NewProc("RegisterHotKey")
	unregisterHotkey  = user.NewProc("UnregisterHotKey")
	installHook       = user.NewProc("SetWindowsHookExW")
	unhook            = user.NewProc("UnhookWindowsHookEx")
	foreground        = user.NewProc("GetForegroundWindow")
	windowProc        = windows.NewCallback(captureProc)
	owner             atomic.Pointer[Capture]
)

const (
	wmCommand = 0x8001 + iota
	wmRelease
	wmTick
	wmDrainTimeout
)

type windowClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type message struct {
	Window  uintptr
	ID      uint32
	W, L    uintptr
	Time    uint32
	X, Y    int32
	Private uint32
}

// Capture serializes device operations on one Windows message thread.
// The network, user callbacks and disk operations never run on this thread.
type Capture struct {
	mu             sync.Mutex
	requests       chan func()
	done           chan struct{}
	controls       chan ControlAction
	bypass         atomic.Bool
	change         func(bool, error)
	hwnd, instance uintptr

	// Thread-local after initialization.
	msg                    message
	locked                 bool
	hotkeys                Hotkeys
	hotkeyIDs              [ControlCount]uintptr
	rightDown              bool
	keyboard, mouse, focus uintptr
	input                  inputState
	frames                 chan<- rtc.GamepadState
	events                 chan<- Event
	last                   rtc.GamepadState
	stopTicks              chan struct{}
	generation             uintptr
}

func (c *Capture) isActive() bool { return c.frames != nil || c.events != nil }

// Controls delivers global audio shortcuts in order while Windows owns input.
func (c *Capture) Controls() <-chan ControlAction { return c.controls }

func (c *Capture) emit(ev Event) {
	if c.events == nil {
		return
	}
	select {
	case c.events <- ev:
	default:
	}
}

func Open(change func(bool, error)) (*Capture, error) {
	c := &Capture{change: change, requests: make(chan func(), 1), done: make(chan struct{}), controls: make(chan ControlAction, 32)}
	if !owner.CompareAndSwap(nil, c) {
		return nil, errors.New("键鼠控制已在运行")
	}
	ready := make(chan error, 1)
	go c.run(ready)
	if err := <-ready; err != nil {
		<-c.done
		return nil, err
	}
	return c, nil
}

func (c *Capture) run(ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(c.done)
	defer close(c.controls)
	defer owner.Store(nil)
	var module windows.Handle
	if err := windows.GetModuleHandleEx(2, nil, &module); err != nil {
		ready <- err
		return
	}
	c.instance = uintptr(module)
	name, _ := windows.UTF16PtrFromString("XboxPipe.Input")
	wc := windowClass{Proc: windowProc, Instance: c.instance, Name: name}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if atom, _, err := registerClass.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		ready <- err
		return
	}
	defer unregisterClass.Call(uintptr(unsafe.Pointer(name)), c.instance)
	hwnd, _, err := createWindow.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, c.instance, 0) // HWND_MESSAGE
	if hwnd == 0 {
		ready <- err
		return
	}
	c.hwnd = hwnd
	defer destroyWindow.Call(hwnd)
	if ok, _, err := registerSession.Call(hwnd, 0); ok == 0 {
		ready <- fmt.Errorf("WTSRegisterSessionNotification: %w", err)
		return
	}
	defer unregisterSession.Call(hwnd)
	defer func() {
		for a := ControlToggle; a < ControlCount; a++ {
			c.bind(a, Hotkey{})
		}
	}()
	defer c.release(false)
	ready <- nil
	msg := &c.msg
	for {
		n, _, _ := syscall.SyscallN(getMessage.Addr(), uintptr(unsafe.Pointer(msg)), 0, 0, 0)
		if int32(n) <= 0 {
			if c.isActive() {
				go c.change(false, errors.New("键鼠消息窗口已关闭"))
			}
			return
		}
		if msg.ID == wmCommand && msg.Window == hwnd {
			select {
			case fn := <-c.requests:
				fn()
			default:
			}
			continue
		}
		syscall.SyscallN(dispatchMessage.Addr(), uintptr(unsafe.Pointer(msg)))
	}
}

func (c *Capture) call(fn func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return errors.New("键鼠控制已关闭")
	default:
	}
	result := make(chan error, 1)
	c.requests <- func() { result <- fn() }
	if ok, _, err := postMessage.Call(c.hwnd, wmCommand, 0, 0); ok == 0 {
		select {
		case <-c.requests:
		default:
		}
		return err
	}
	select {
	case err := <-result:
		return err
	case <-c.done:
		return errors.New("键鼠控制已关闭")
	}
}

func (c *Capture) Close() {
	c.bypass.Store(true)
	for {
		err := c.call(func() error {
			postQuit.Call(0)
			return nil
		})
		if err == nil {
			<-c.done
			return
		}
		select {
		case <-c.done:
			return
		case <-time.After(10 * time.Millisecond): // retry if the queue was full
		}
	}
}

func (c *Capture) SetHotkey(a ControlAction, h Hotkey) error {
	return c.call(func() error { return c.bind(a, h) })
}

func (c *Capture) bind(a ControlAction, h Hotkey) error {
	if h == c.hotkeys[a] {
		return nil
	}
	// Register the new binding first so a conflict preserves the old one.
	id := uintptr(a) * 2
	if c.hotkeyIDs[a] == id {
		id++
	}
	switch h.VK {
	case 0: // suspended for the foreground recorder
	case RightCtrl:
		if err := rawSink(c.hwnd, keyboardUsage); err != nil {
			return err
		}
	default:
		mods := uintptr(h.Modifiers)
		if !a.Repeats() {
			mods |= 0x4000 // MOD_NOREPEAT
		}
		if ok, _, err := registerHotkey.Call(c.hwnd, id, mods, uintptr(h.VK)); ok == 0 {
			return fmt.Errorf("无法注册 %s，请换一个快捷键 (%w)", h, err)
		}
	}
	switch c.hotkeys[a].VK {
	case 0:
	case RightCtrl:
		rawSink(0, keyboardUsage)
	default:
		unregisterHotkey.Call(c.hwnd, c.hotkeyIDs[a])
	}
	c.hotkeys[a], c.hotkeyIDs[a], c.rightDown = h, id, false
	return nil
}

func (c *Capture) Start(sensitivity float64, frames chan<- rtc.GamepadState) error {
	return c.call(func() error {
		if c.hotkeys[ControlToggle].VK == 0 || frames == nil {
			return errors.New("请先设置可用的切换快捷键")
		}
		if c.isActive() {
			return errors.New("正在接管键鼠")
		}
		c.release(false)
		c.input = inputState{hotkeys: c.hotkeys, mapper: *NewMapper(sensitivity), native: *NewNativeTracker(sensitivity)}
		c.input.inherit()
		c.focus, _, _ = foreground.Call()
		if c.focus == 0 || c.locked {
			return errors.New("请在桌面解锁后重试")
		}
		if err := c.install(); err != nil {
			return err
		}
		c.frames = frames
		c.generation++
		c.stopTicks = make(chan struct{})
		c.bypass.Store(false)
		go pumpTicks(c.hwnd, c.generation, c.stopTicks)
		return nil
	})
}

func (c *Capture) StartMode(mode string, sensitivity float64, mapping KeyMap, events chan<- Event) error {
	return c.call(func() error {
		if c.hotkeys[ControlToggle].VK == 0 || events == nil {
			return errors.New("请先设置可用的切换快捷键")
		}
		if c.isActive() {
			return errors.New("正在接管键鼠")
		}
		c.release(false)
		useNative := config.NormalizeKBMMode(mode) == config.KBMModeNative
		c.input = inputState{
			hotkeys:   c.hotkeys,
			mapping:   mapping,
			useNative: useNative,
			mapper:    *NewMapper(sensitivity),
			native:    *NewNativeTracker(sensitivity),
		}
		c.input.inherit()
		c.focus, _, _ = foreground.Call()
		if c.focus == 0 || c.locked {
			return errors.New("请在桌面解锁后重试")
		}
		if err := c.install(); err != nil {
			return err
		}
		c.events = events
		c.generation++
		c.stopTicks = make(chan struct{})
		c.bypass.Store(false)
		go pumpTicks(c.hwnd, c.generation, c.stopTicks)
		return nil
	})
}

func (c *Capture) install() error {
	// Resolve the forwarding procedure before entering either callback.
	if err := nextHook.Find(); err != nil {
		return err
	}
	if err := rawSink(c.hwnd, mouseUsage); err != nil {
		return fmt.Errorf("Raw Input: %w", err)
	}
	// Keep the global registration reserved. The hook consumes the chord
	// first. WM_HOTKEY is a fallback if Windows ever removes the hook.
	var err error
	c.keyboard, _, err = installHook.Call(13, keyboardProc, c.instance, 0)
	if c.keyboard != 0 {
		c.mouse, _, err = installHook.Call(14, mouseProc, c.instance, 0)
	}
	if c.mouse == 0 {
		rawSink(0, mouseUsage)
		c.release(false)
		return fmt.Errorf("SetWindowsHookEx: %w", err)
	}
	return nil
}

func pumpTicks(hwnd, gen uintptr, done <-chan struct{}) {
	t := time.NewTicker(8 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			syscall.SyscallN(postMessage.Addr(), hwnd, wmTick, gen, 0)
		}
	}
}

func (c *Capture) SetSensitivity(v float64) error {
	return c.call(func() error {
		clamped := config.ClampSensitivity(v)
		c.input.mapper.sensitivity = clamped
		c.input.native.SetSensitivity(clamped)
		return nil
	})
}

func (c *Capture) Release() error {
	// Fail open even if a full message queue delays the release request.
	c.bypass.Store(true)
	return c.call(func() error {
		if c.isActive() {
			c.release(false)
		}
		return nil
	})
}

func (c *Capture) release(drain bool) {
	c.input.exiting = true
	if c.mouse != 0 {
		unhook.Call(c.mouse)
		c.mouse = 0
		rawSink(0, mouseUsage)
	}
	if c.keyboard != 0 {
		if drain && c.input.drain != 0 {
			// All other input already passes. Consume only the toggle's repeat
			// and matching up. Bound the wait in case the device disappears.
			hwnd, gen := c.hwnd, c.generation
			time.AfterFunc(time.Second, func() { postMessage.Call(hwnd, wmDrainTimeout, gen, 0) })
		} else {
			unhook.Call(c.keyboard)
			c.keyboard = 0
			c.input.drain = 0
		}
	}
	if c.stopTicks != nil {
		close(c.stopTicks)
		c.stopTicks = nil
	}
	if c.input.useNative && c.events != nil {
		c.input.native.ReleaseAll(c.emit)
	} else {
		c.input.native.ReleaseAll(nil)
	}
	c.frames = nil
	c.events = nil
	c.last = c.input.mapper.Reset()
	c.rightDown = false
}

func (c *Capture) giveBack(reason error, drain bool) {
	active := c.isActive()
	c.release(drain)
	if active {
		go c.change(false, reason)
	}
}

func (c *Capture) tick() {
	if c.bypass.Load() {
		// Release/Close was requested by the controller itself.
		c.release(false)
		return
	}
	focus, _, _ := foreground.Call()
	if c.input.exiting || focus != c.focus {
		c.giveBack(nil, c.input.exiting)
		return
	}
	c.sample()
}

func (c *Capture) sample() {
	if c.input.useNative {
		if st, ok := c.input.native.FlushMouse(); ok {
			select {
			case c.events <- Event{Kind: EventMouse, Mouse: st}:
			default:
				c.giveBack(errors.New("输入发送阻塞，键鼠已交还电脑"), false)
			}
		}
		return
	}
	s := c.input.mapper.Step()
	if s == c.last && s.LeftThumbX == 0 && s.LeftThumbY == 0 && s.RightThumbX == 0 && s.RightThumbY == 0 {
		return
	}
	if c.events != nil {
		select {
		case c.events <- Event{Kind: EventGamepad, Gamepad: s}:
			c.last = s
		default:
			c.giveBack(errors.New("输入发送阻塞，键鼠已交还电脑"), false)
		}
		return
	}
	select {
	case c.frames <- s:
		c.last = s
	default:
		c.giveBack(errors.New("输入发送阻塞，键鼠已交还电脑"), false)
	}
}

func captureProc(hwnd, id, wp, lp uintptr) uintptr {
	if c := owner.Load(); c != nil && hwnd == c.hwnd && hwnd != 0 {
		switch id {
		case 0x0312: // WM_HOTKEY
			a := ControlAction(wp / 2)
			if a <= ControlNone || a >= ControlCount || wp != c.hotkeyIDs[a] {
				return 0
			}
			h := c.hotkeys[a]
			if h.VK == 0 || uint32(lp>>16) != h.VK || uint32(lp)&(Alt|Ctrl|Shift|Win) != h.Modifiers {
				return 0
			}
			if a == ControlToggle {
				if c.isActive() {
					c.giveBack(nil, false)
				} else if c.keyboard == 0 {
					go c.change(true, nil)
				}
			} else if !c.isActive() {
				// During capture the hook already consumed the chord. Never
				// block the Windows message pump on an audio operation.
				select {
				case c.controls <- a:
				default:
				}
			}
			return 0
		case 0xff: // WM_INPUT requires DefWindowProc cleanup.
			c.raw(lp)
		case wmTick:
			if wp == c.generation && c.isActive() {
				c.tick()
			}
			return 0
		case wmRelease:
			if c.input.exiting && (c.isActive() || c.input.drain == 0) {
				c.giveBack(nil, true)
			}
			return 0
		case wmDrainTimeout:
			if wp == c.generation && !c.isActive() {
				c.release(false)
			}
			return 0
		case 0x02b1: // WM_WTSSESSION_CHANGE
			switch wp {
			case 2, 4, 6, 7: // console or remote disconnect, logoff, lock
				c.locked = true
				c.giveBack(nil, false)
			case 1, 3, 5, 8:
				c.locked = false
			}
			return 0
		case 0x0008, 0x0010, 0x0016: // focus loss, close, end session
			c.giveBack(nil, false)
			return 0
		case 0x001c: // WM_ACTIVATEAPP
			if wp == 0 {
				c.giveBack(nil, false)
			}
		}
	}
	r, _, _ := syscall.SyscallN(defWindow.Addr(), hwnd, id, wp, lp)
	return r
}
