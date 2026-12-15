// Package tray implements the Windows notification icon and its flyout.
// A single locked OS thread owns every HWND, menu, HICON and drawing object.
package tray

import (
	"strings"

	"golang.org/x/sys/windows"
)

var (
	user             = windows.NewLazySystemDLL("user32.dll")
	shell            = windows.NewLazySystemDLL("shell32.dll")
	gdi              = windows.NewLazySystemDLL("gdi32.dll")
	dwmAttribute     = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	monitorDPI       = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
	dpiContext       = user.NewProc("SetProcessDpiAwarenessContext")
	registerClass    = user.NewProc("RegisterClassExW")
	unregisterClass  = user.NewProc("UnregisterClassW")
	registerMessage  = user.NewProc("RegisterWindowMessageW")
	loadCursor       = user.NewProc("LoadCursorW")
	setCursor        = user.NewProc("SetCursor")
	createWindow     = user.NewProc("CreateWindowExW")
	destroyWindow    = user.NewProc("DestroyWindow")
	findWindow       = user.NewProc("FindWindowW")
	defWindow        = user.NewProc("DefWindowProcW")
	getMessage       = user.NewProc("GetMessageW")
	translateMessage = user.NewProc("TranslateMessage")
	dispatchMessage  = user.NewProc("DispatchMessageW")
	postMessage      = user.NewProc("PostMessageW")
	sendMessage      = user.NewProc("SendMessageW")
	postQuit         = user.NewProc("PostQuitMessage")
	messageBox       = user.NewProc("MessageBoxW")
	cursorPos        = user.NewProc("GetCursorPos")
	clientRect       = user.NewProc("GetClientRect")
	windowDPI        = user.NewProc("GetDpiForWindow")
	monitorFromPoint = user.NewProc("MonitorFromPoint")
	getMonitorInfo   = user.NewProc("GetMonitorInfoW")
	setWindowPos     = user.NewProc("SetWindowPos")
	setForeground    = user.NewProc("SetForegroundWindow")
	showWindow       = user.NewProc("ShowWindow")
	setLayeredAttr   = user.NewProc("SetLayeredWindowAttributes")
	setCapture       = user.NewProc("SetCapture")
	getCapture       = user.NewProc("GetCapture")
	releaseCapture   = user.NewProc("ReleaseCapture")
	trackMouse       = user.NewProc("TrackMouseEvent")
	notifyIcon       = shell.NewProc("Shell_NotifyIconW")
	iconRect         = shell.NewProc("Shell_NotifyIconGetRect")
	createIcon       = user.NewProc("CreateIconFromResourceEx")
	destroyIcon      = user.NewProc("DestroyIcon")
	createMenu       = user.NewProc("CreatePopupMenu")
	appendMenu       = user.NewProc("AppendMenuW")
	destroyMenu      = user.NewProc("DestroyMenu")
	trackMenu        = user.NewProc("TrackPopupMenu")
	invalidate       = user.NewProc("InvalidateRect")
	setTimer         = user.NewProc("SetTimer")
	killTimer        = user.NewProc("KillTimer")
	systemParameters = user.NewProc("SystemParametersInfoW")
	beginPaint       = user.NewProc("BeginPaint")
	endPaint         = user.NewProc("EndPaint")
	drawText         = user.NewProc("DrawTextW")
	createDC         = gdi.NewProc("CreateCompatibleDC")
	deleteDC         = gdi.NewProc("DeleteDC")
	createDIB        = gdi.NewProc("CreateDIBSection")
	selectObject     = gdi.NewProc("SelectObject")
	deleteObject     = gdi.NewProc("DeleteObject")
	createFont       = gdi.NewProc("CreateFontW")
	setBKMode        = gdi.NewProc("SetBkMode")
	setTextColor     = gdi.NewProc("SetTextColor")
	bitBlt           = gdi.NewProc("BitBlt")
	flush            = gdi.NewProc("GdiFlush")
)

const (
	wmActivate       = 0x0006
	wmPaint          = 0x000f
	wmClose          = 0x0010
	wmEndSession     = 0x0016
	wmErase          = 0x0014
	wmNCLButtonDown  = 0x00a1
	wmKey            = 0x0100
	wmKeyUp          = 0x0101
	wmSysKey         = 0x0104
	wmSysKeyUp       = 0x0105
	wmTimer          = 0x0113
	htCaption        = 2
	wmMoveMouse      = 0x0200
	wmLeftDown       = 0x0201
	wmLeftUp         = 0x0202
	wmRightUp        = 0x0205
	wmWheel          = 0x020a
	wmCaptureChanged = 0x0215
	wmDPIChanged     = 0x02e0
	wmLeave          = 0x02a3
	wmTray           = 0x8001
	wmRefresh        = 0x8002
	wmShow           = 0x8003
	wmFinished       = 0x8004
	wmStartInput     = 0x8005
	nimAdd           = 0
	nimModify        = 1
	nimDelete        = 2
	nifMessage       = 1
	nifIcon          = 2
	nifTip           = 4
	nifInfo          = 16
)

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type monitorInfo struct {
	Size          uint32
	Monitor, Work rect
	Flags         uint32
}
type msg struct {
	Window  uintptr
	ID      uint32
	W, L    uintptr
	Time    uint32
	Point   point
	Private uint32
}
type windowClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type iconData struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, Mask        uint32
	Info               [256]uint16
	Timeout            uint32
	Title              [64]uint16
	InfoFlags          uint32
	GUID               windows.GUID
	BalloonIcon        uintptr
}
type identifier struct {
	Size   uint32
	Window uintptr
	ID     uint32
	GUID   windows.GUID
}
type paintStruct struct {
	DC                 uintptr
	Erase              int32
	Area               rect
	Restore, IncUpdate int32
	Reserved           [32]byte
}
type bitmapInfo struct {
	Size                   uint32
	Width, Height          int32
	Planes, Bits           uint16
	Compression, ImageSize uint32
	XPels, YPels           int32
	Used, Important        uint32
}

func wide(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}
func fillText(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	clear(dst)
	copy(dst[:len(dst)-1], u)
}
