package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

const eventFlag = wca.AUDCLNT_STREAMFLAGS_EVENTCALLBACK

// WAVEFORMATEXTENSIBLE is packed. Its extension starts at offset 18, not
// unsafe.Sizeof(WAVEFORMATEX), which includes padding on amd64.
func nativeFloat(f *wca.WAVEFORMATEX) bool {
	if f.NChannels != 2 || f.NSamplesPerSec != Rate || f.WBitsPerSample != 32 || f.NBlockAlign != 8 {
		return false
	}
	if f.WFormatTag == 3 {
		return true
	}
	if f.WFormatTag != 0xfffe || f.CbSize < 22 {
		return false
	}
	raw := unsafe.Slice((*byte)(unsafe.Pointer(f)), 40)
	valid := binary.LittleEndian.Uint16(raw[18:])
	mask := binary.LittleEndian.Uint32(raw[20:])
	subtype := *(*ole.GUID)(unsafe.Pointer(&raw[24]))
	return (valid == 0 || valid == 32) && (mask == 0 || mask == 3) && subtype == *ole.NewGUID("{00000003-0000-0010-8000-00AA00389B71}")
}

// go-wca v0.3.0 passes &ctx for the DWORD parameter of IMMDevice.Activate.
func activate[T any](d *wca.IMMDevice, id *ole.GUID) (*T, error) {
	var obj *T
	hr, _, _ := syscall.SyscallN(d.VTable().Activate, uintptr(unsafe.Pointer(d)), uintptr(unsafe.Pointer(id)), ole.CLSCTX_ALL, 0, uintptr(unsafe.Pointer(&obj)))
	if hr != 0 {
		return nil, ole.NewError(hr)
	}
	return obj, nil
}

func initialize(d *wca.IMMDevice) (*wca.IAudioClient, uint32, string, error) {
	ac, err := activate[wca.IAudioClient](d, wca.IID_IAudioClient)
	if err != nil {
		return nil, 0, "", err
	}
	var mix *wca.WAVEFORMATEX
	if err = ac.GetMixFormat(&mix); err != nil {
		ac.Release()
		return nil, 0, "", err
	}
	defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(mix)))
	info := fmt.Sprintf("%d Hz, %d ch, %d bit", mix.NSamplesPerSec, mix.NChannels, mix.WBitsPerSample)
	flags := uint32(eventFlag)
	format := mix
	if nativeFloat(mix) {
		// A failed Initialize may make that client unusable. Keep an untouched
		// IAudioClient for drivers that only support the default shared period.
		if low, e := activate[wca.IAudioClient3](d, wca.IID_IAudioClient3); e == nil {
			var def, unit, minimum, maximum uint32
			if low.GetSharedModeEnginePeriod(mix, &def, &unit, &minimum, &maximum) == nil && minimum > 0 &&
				low.InitializeSharedAudioStream(eventFlag, minimum, mix, nil) == nil {
				ac.Release()
				return &low.IAudioClient, minimum, info, nil
			}
			low.Release()
		}
	} else {
		// Windows' shared-mode matrixer and high-quality SRC handle 44.1 kHz,
		// integer formats and speaker layouts other than stereo.
		flags |= wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY
		format = &wca.WAVEFORMATEX{WFormatTag: 3, NChannels: 2, NSamplesPerSec: Rate, NAvgBytesPerSec: Rate * 8, NBlockAlign: 8, WBitsPerSample: 32}
		info += ", system conversion"
	}
	if err = ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, flags, 0, 0, format, nil); err != nil {
		ac.Release()
		return nil, 0, "", fmt.Errorf("WASAPI shared mode (%s): %w", info, err)
	}
	var period, minimum wca.REFERENCE_TIME
	if ac.GetDevicePeriod(&period, &minimum) != nil {
		period = 0
	}
	return ac, uint32((int64(period)*Rate + 9999999) / 10000000), info, nil
}

func Play(ctx context.Context, device Device, ring *Ring, ready func(string)) error {
	return withDevices(wca.ERender, func(ds []Device, eps []*wca.IMMDevice) error {
		for i, d := range ds {
			if d.ID == device.ID {
				return render(ctx, eps[i], ring, ready)
			}
		}
		return fmt.Errorf("output device disconnected: %s", device.Name)
	})
}

func render(ctx context.Context, d *wca.IMMDevice, ring *Ring, ready func(string)) error {
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(event)
	ac, period, info, err := initialize(d)
	if err != nil {
		return err
	}
	defer ac.Release()
	if err = ac.SetEventHandle(uintptr(event)); err != nil {
		return err
	}
	var size uint32
	if err = ac.GetBufferSize(&size); err != nil {
		return err
	}
	var out *wca.IAudioRenderClient
	if err = ac.GetService(wca.IID_IAudioRenderClient, &out); err != nil {
		return err
	}
	defer out.Release()
	// Leave up to 2 ms of scheduling margin. A partially filled endpoint
	// can accept the tail of the next packet instead of inserting a gap.
	reserve := size
	if period > 0 {
		reserve = min(size, period+min(period/2, Rate/500))
	}
	scratch := make([]int16, size*2)
	var data *byte
	if err = out.GetBuffer(reserve, &data); err != nil {
		return err
	}
	if err = out.ReleaseBuffer(reserve, wca.AUDCLNT_BUFFERFLAGS_SILENT); err != nil {
		return err
	}
	if err = ac.Start(); err != nil {
		return err
	}
	defer ac.Stop()
	ready(fmt.Sprintf("%s, period %.2f ms, buffer %d frames", info, float64(period)/48, size))
	var timeouts int
	for ctx.Err() == nil {
		status, err := windows.WaitForSingleObject(event, 100)
		if err != nil {
			return err
		}
		if status == uint32(windows.WAIT_TIMEOUT) {
			timeouts++
			if timeouts >= 20 {
				return errors.New("WASAPI render event timed out")
			}
			continue
		}
		timeouts = 0
		var padding uint32
		if err = ac.GetCurrentPadding(&padding); err != nil {
			return err
		}
		if padding >= size {
			continue
		}
		n := ring.request(reserve-min(reserve, padding), size-padding)
		if n == 0 {
			continue
		}
		if err = out.GetBuffer(n, &data); err != nil {
			return err
		}
		ring.Render(unsafe.Slice((*float32)(unsafe.Pointer(data)), 2*n), scratch)
		if err = out.ReleaseBuffer(n, 0); err != nil {
			return err
		}
	}
	return nil
}
