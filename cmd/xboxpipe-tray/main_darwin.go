// Command xboxpipe-tray runs the macOS menu bar app. Login launches it idle.
package main

/*
#cgo LDFLAGS: -framework AppKit -framework ServiceManagement
#include <stdlib.h>
#include "menu_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"xboxpipe/internal/bridge"
	"xboxpipe/internal/config"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xal"
)

func init() { runtime.LockOSThread() }

var (
	controller *bridge.Controller
	appContext context.Context
	signingIn  atomic.Bool
)

func main() {
	opts, err := bridge.Parse(nil, true)
	if err != nil {
		panic(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	appContext = ctx
	controller = bridge.New(opts)
	done := make(chan struct{})
	go func() {
		defer close(done)
		controller.Run(ctx)
		C.xpStop()
	}()
	C.xpRun()
	cancel()
	controller.Stop()
	<-done
}

func flagValue(enabled bool) C.int {
	if enabled {
		return 1
	}
	return 0
}

//export xpUpdate
func xpUpdate() {
	s := controller.State()
	label := string(s.Status)
	busy := signingIn.Load()
	switch {
	case busy:
		label = "正在登录 Microsoft…"
	case s.Status == bridge.Error:
		label = "连接失败，请检查登录和主机状态"
	case s.Status == bridge.Connected:
		label = s.Console + " · 已连接"
	case s.Status == bridge.Preparing || s.Status == bridge.Reconnecting:
		label = fmt.Sprintf("%s · %d 秒", s.Status, s.StreamWait/time.Second)
	}
	idle := s.Status == bridge.Idle || s.Status == bridge.Disconnected || s.Status == bridge.Error
	text := C.CString(label)
	defer C.free(unsafe.Pointer(text))
	C.xpRefresh(text, C.int(math.Round(s.Volume*100)), flagValue(s.Muted), flagValue(s.MicEnabled), flagValue(!busy), flagValue(idle && !busy))
}

//export xpAction
func xpAction(action C.int) {
	switch action {
	case C.XPConnect:
		if !signingIn.Load() {
			controller.Reconnect()
		}
	case C.XPVolumeUp:
		controller.SetVolume(controller.Volume() + .05)
	case C.XPVolumeDown:
		controller.SetVolume(controller.Volume() - .05)
	case C.XPMute:
		controller.SetMuted(!controller.Muted())
	case C.XPMicrophone:
		controller.SetMicEnabled(!controller.MicEnabled())
	case C.XPSignIn:
		if signingIn.CompareAndSwap(false, true) {
			go signIn()
		}
	}
}

func message(text string) {
	s := C.CString(text)
	defer C.free(unsafe.Pointer(s))
	C.xpMessage(s)
}

// Only a user selection starts the interactive device-code flow.
func signIn() {
	defer signingIn.Store(false)
	ctx, cancel := context.WithTimeout(appContext, 15*time.Minute)
	defer cancel()
	store, err := config.Default()
	if err != nil {
		message("无法打开钥匙串。")
		return
	}
	client, err := transport.Client("")
	if err != nil {
		message("无法初始化网络连接。")
		return
	}
	defer client.CloseIdleConnections()
	auth := xal.Client{HTTP: client, Store: store}
	err = auth.LoginDeviceCode(ctx, func(dc xal.DeviceCode) {
		message(fmt.Sprintf("在 Microsoft 登录页面输入代码 %s\n\n%s", dc.UserCode, dc.VerificationURI))
		_ = exec.CommandContext(ctx, "/usr/bin/open", dc.VerificationURI).Run()
	})
	if err == nil {
		message("已登录。选择「连接 Xbox」即可开始串流。")
	} else if !errors.Is(err, context.Canceled) {
		message("登录未完成，请重新登录。")
	}
}
