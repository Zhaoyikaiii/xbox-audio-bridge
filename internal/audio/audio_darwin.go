package audio

/*
#cgo LDFLAGS: -framework AVFoundation -framework CoreFoundation -framework Foundation
int microphoneAuthorization(void);
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"github.com/gen2brain/malgo"
)

const periodFrames = Rate / 100

func coreAudio() (*malgo.AllocatedContext, error) {
	ctx, err := malgo.InitContext([]malgo.Backend{malgo.BackendCoreaudio}, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, fmt.Errorf("initialize Core Audio: %w", err)
	}
	return ctx, nil
}

func closeCoreAudio(ctx *malgo.AllocatedContext) {
	_ = ctx.Uninit()
	ctx.Free()
}

func Devices() ([]Device, error)      { return devices(malgo.Playback) }
func InputDevices() ([]Device, error) { return devices(malgo.Capture) }

func devices(kind malgo.DeviceType) ([]Device, error) {
	ctx, err := coreAudio()
	if err != nil {
		return nil, err
	}
	defer closeCoreAudio(ctx)
	return listDevices(ctx.Context, kind)
}

func listDevices(ctx malgo.Context, kind malgo.DeviceType) ([]Device, error) {
	info, err := ctx.Devices(kind)
	if err != nil {
		return nil, fmt.Errorf("enumerate Core Audio devices: %w", err)
	}
	devices := make([]Device, 0, len(info))
	for _, d := range info {
		devices = append(devices, Device{Index: len(devices) + 1, Name: d.Name(), ID: d.ID.String(), Default: d.IsDefault != 0})
	}
	return devices, nil
}

func startDevice(ctx malgo.Context, kind malgo.DeviceType, selected Device, data malgo.DataProc) (*malgo.Device, <-chan struct{}, error) {
	id, err := malgo.ParseDeviceID(selected.ID)
	if err != nil {
		return nil, nil, err
	}
	cfg := malgo.DefaultDeviceConfig(kind)
	cfg.SampleRate = Rate
	cfg.PeriodSizeInFrames = periodFrames
	// malgo copies this pointer's bytes into C-owned memory during InitDevice.
	switch kind {
	case malgo.Playback:
		cfg.Playback.DeviceID = unsafe.Pointer(&id)
		cfg.Playback.Format, cfg.Playback.Channels = malgo.FormatF32, Channels
	case malgo.Capture:
		cfg.Capture.DeviceID = unsafe.Pointer(&id)
		cfg.Capture.Format, cfg.Capture.Channels = malgo.FormatS16, 1
	}
	stopped := make(chan struct{}, 1)
	d, err := malgo.InitDevice(ctx, cfg, malgo.DeviceCallbacks{Data: data, Stop: func() {
		select {
		case stopped <- struct{}{}:
		default:
		}
	}})
	if err != nil {
		return nil, nil, fmt.Errorf("open Core Audio device %q: %w", selected.Name, err)
	}
	if err = d.Start(); err != nil {
		d.Uninit()
		return nil, nil, fmt.Errorf("start Core Audio device %q: %w", selected.Name, err)
	}
	return d, stopped, nil
}

func Play(ctx context.Context, device Device, ring *Ring, ready func(string)) error {
	ca, err := coreAudio()
	if err != nil {
		return err
	}
	defer closeCoreAudio(ca)
	var scratch [periodFrames * Channels]int16
	d, stopped, err := startDevice(ca.Context, malgo.Playback, device, func(out, _ []byte, frames uint32) {
		if len(out) == 0 {
			return
		}
		samples := unsafe.Slice((*float32)(unsafe.Pointer(unsafe.SliceData(out))), int(frames)*Channels)
		for len(samples) > 0 {
			n := min(len(samples), len(scratch))
			ring.Render(samples[:n], scratch[:])
			samples = samples[n:]
		}
	})
	if err != nil {
		return err
	}
	defer d.Uninit()
	if ready != nil {
		ready(fmt.Sprintf("Core Audio, %s (%d Hz, %d channels)", device.Name, d.PlaybackInternalSampleRate(), d.PlaybackInternalChannels()))
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-stopped:
		return errors.New("Core Audio playback stopped")
	}
}

type Capture struct {
	frames  chan Frame
	stop    chan struct{}
	done    chan struct{}
	closing sync.Once
	err     error
}

func OpenCapture(ctx context.Context, name string) (*Capture, error) {
	ca, err := coreAudio()
	if err != nil {
		return nil, err
	}
	d, stopped, capture, err := openCapture(ctx, ca.Context, name)
	if err != nil {
		closeCoreAudio(ca)
		return nil, err
	}
	go func() {
		select {
		case <-capture.stop:
		case <-stopped:
			capture.err = errors.New("Core Audio microphone stopped")
		}
		d.Uninit()
		closeCoreAudio(ca)
		close(capture.frames)
		close(capture.done)
	}()
	return capture, nil
}

func openCapture(ctx context.Context, ca malgo.Context, name string) (*malgo.Device, <-chan struct{}, *Capture, error) {
	ds, err := listDevices(ca, malgo.Capture)
	if err != nil {
		return nil, nil, nil, err
	}
	device, err := Select(ds, name)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := authorizeMicrophone(ctx); err != nil {
		return nil, nil, nil, err
	}
	c := &Capture{frames: make(chan Frame, 2), stop: make(chan struct{}), done: make(chan struct{})}
	var frame Frame
	filled := 0
	d, stopped, err := startDevice(ca, malgo.Capture, device, func(_, in []byte, frames uint32) {
		if len(in) == 0 {
			return
		}
		samples := unsafe.Slice((*int16)(unsafe.Pointer(unsafe.SliceData(in))), int(frames))
		for len(samples) > 0 {
			n := copy(frame[filled:], samples)
			samples = samples[n:]
			filled += n
			if filled == len(frame) {
				select {
				case c.frames <- frame:
				default:
				}
				filled = 0
			}
		}
	})
	return d, stopped, c, err
}

func authorizeMicrophone(ctx context.Context) error {
	poll := time.NewTicker(200 * time.Millisecond)
	defer poll.Stop()
	for ctx.Err() == nil {
		switch C.microphoneAuthorization() {
		case 1:
			return nil
		case 0:
			return errors.New("microphone access denied; check macOS Privacy & Security > Microphone")
		}
		select {
		case <-ctx.Done():
		case <-poll.C:
		}
	}
	return ctx.Err()
}

func (c *Capture) Frames() <-chan Frame { return c.frames }

func (c *Capture) Close() error {
	c.closing.Do(func() { close(c.stop) })
	<-c.done
	return c.err
}
