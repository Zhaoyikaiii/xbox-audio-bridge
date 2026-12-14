package audio

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

type Device struct {
	Index    int
	Name, ID string
	Default  bool
}

// Keep the enumerator, clients, buffers and Release calls on one COM thread.
func withDevices(flow uint32, fn func([]Device, []*wca.IMMDevice) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		var oe *ole.OleError
		if !errors.As(err, &oe) || oe.Code() != 1 {
			return err
		} // S_FALSE is also success.
	}
	defer ole.CoUninitialize()
	var enum *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, ole.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &enum); err != nil {
		return err
	}
	defer enum.Release()
	var def *wca.IMMDevice
	var defaultID string
	if enum.GetDefaultAudioEndpoint(flow, wca.EConsole, &def) == nil {
		defer def.Release()
		defaultID, _ = deviceID(def)
	}
	var list *wca.IMMDeviceCollection
	if err := enum.EnumAudioEndpoints(flow, wca.DEVICE_STATE_ACTIVE, &list); err != nil {
		return err
	}
	defer list.Release()
	var count uint32
	if err := list.GetCount(&count); err != nil {
		return err
	}
	var devices []Device
	var endpoints []*wca.IMMDevice
	for i := uint32(0); i < count; i++ {
		var d *wca.IMMDevice
		if err := list.Item(i, &d); err != nil {
			return err
		}
		defer d.Release()
		id, err := deviceID(d)
		if err != nil {
			return err
		}
		devices = append(devices, Device{len(devices) + 1, friendlyName(d, id), id, id == defaultID})
		endpoints = append(endpoints, d)
	}
	return fn(devices, endpoints)
}

func deviceID(d *wca.IMMDevice) (string, error) {
	var id *uint16
	hr, _, _ := syscall.SyscallN(d.VTable().GetId, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(&id)))
	if hr != 0 {
		return "", ole.NewError(hr)
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(id)))
	return windows.UTF16PtrToString(id), nil
}

func friendlyName(d *wca.IMMDevice, fallback string) string {
	var store *wca.IPropertyStore
	if d.OpenPropertyStore(wca.STGM_READ, &store) != nil {
		return fallback
	}
	defer store.Release()
	var v wca.PROPVARIANT
	if store.GetValue(&wca.PKEY_Device_FriendlyName, &v) != nil || v.VT != ole.VT_LPWSTR || v.Val == 0 {
		return fallback
	}
	return v.String() // go-wca frees the LPWSTR here
}

func Devices() ([]Device, error) {
	return devices(wca.ERender)
}

func InputDevices() ([]Device, error) {
	return devices(wca.ECapture)
}

func devices(flow uint32) ([]Device, error) {
	var devices []Device
	err := withDevices(flow, func(ds []Device, _ []*wca.IMMDevice) error { devices = ds; return nil })
	return devices, err
}

func Select(devices []Device, name string) (Device, error) {
	var matches []Device
	for _, d := range devices {
		if (name == "" && d.Default) || name == strconv.Itoa(d.Index) || name == d.ID {
			return d, nil
		}
		if name != "" && strings.EqualFold(name, d.Name) {
			matches = append(matches, d)
		}
	}
	if len(matches) == 0 && name != "" {
		for _, d := range devices {
			if strings.Contains(strings.ToLower(d.Name), strings.ToLower(name)) {
				matches = append(matches, d)
			}
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return Device{}, fmt.Errorf("ambiguous device %q, use its index", name)
	}
	return Device{}, fmt.Errorf("no active device matching %q, check devices", name)
}
