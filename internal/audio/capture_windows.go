package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
	"golang.org/x/sys/windows"
)

// Frame is one 20 ms mono Opus input frame. Channel sends copy the samples,
// so neither WASAPI memory nor a mutable scratch buffer escapes the producer.
type Frame [Rate / 50]int16

type Capture struct {
	frames   chan Frame
	done     chan struct{}
	err      error
	stopping atomic.Bool
	mu       sync.Mutex // serializes wakeup with CloseHandle
	event    windows.Handle
}

func OpenCapture(name string) (*Capture, error) {
	c := &Capture{frames: make(chan Frame, 2), done: make(chan struct{})}
	ready := make(chan struct{})
	go func() {
		c.err = withDevices(wca.ECapture, func(ds []Device, eps []*wca.IMMDevice) error {
			if len(ds) == 0 {
				return errors.New("未找到可用麦克风")
			}
			d, err := Select(ds, name)
			if err != nil {
				return fmt.Errorf("麦克风不可用: %w", err)
			}
			return c.record(eps[d.Index-1], ready)
		})
		close(c.frames)
		close(c.done)
	}()
	select {
	case <-ready:
		return c, nil
	case <-c.done:
		return nil, fmt.Errorf("无法打开麦克风，请检查设备及隐私权限: %w", c.err)
	}
}

func (c *Capture) Frames() <-chan Frame { return c.frames }

// Close wakes even a stalled endpoint. done closes after Stop, Release and
// CoUninitialize on the capturing thread, including on device removal.
func (c *Capture) Close() error {
	c.stopping.Store(true)
	c.mu.Lock()
	if c.event != 0 {
		windows.SetEvent(c.event)
	}
	c.mu.Unlock()
	<-c.done
	return c.err
}

func captureClient(d *wca.IMMDevice) (*wca.IAudioClient, converter, error) {
	var cv converter
	ac, err := activate[wca.IAudioClient](d, wca.IID_IAudioClient)
	if err != nil {
		return nil, cv, err
	}
	pcm := wca.WAVEFORMATEX{WFormatTag: 1, NChannels: 1, NSamplesPerSec: Rate, NAvgBytesPerSec: Rate * 2, NBlockAlign: 2, WBitsPerSample: 16}
	flags := uint32(eventFlag | wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY)
	if err = ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, flags, 0, 0, &pcm, nil); err == nil {
		return ac, converter{rate: Rate, channels: 1, width: 2}, nil
	}
	ac.Release()
	// Failed Initialize calls can poison the client. Retry with a fresh one
	// and the actual shared-mode format, including WAVEFORMATEXTENSIBLE.
	ac, err = activate[wca.IAudioClient](d, wca.IID_IAudioClient)
	if err != nil {
		return nil, cv, err
	}
	var mix *wca.WAVEFORMATEX
	if err = ac.GetMixFormat(&mix); err == nil {
		defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(mix)))
		if cv, err = mixConverter(mix); err == nil {
			err = ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, eventFlag, 0, 0, mix, nil)
		}
	}
	if err != nil {
		ac.Release()
		return nil, cv, err
	}
	return ac, cv, nil
}

func (c *Capture) record(d *wca.IMMDevice, ready chan struct{}) error {
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.event = event
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.event = 0
		windows.CloseHandle(event)
		c.mu.Unlock()
	}()
	ac, cv, err := captureClient(d)
	if err != nil {
		return err
	}
	defer ac.Release()
	if err = ac.SetEventHandle(uintptr(event)); err != nil {
		return err
	}
	var in *wca.IAudioCaptureClient
	if err = ac.GetService(wca.IID_IAudioCaptureClient, &in); err != nil {
		return err
	}
	defer in.Release()
	if err = ac.Start(); err != nil {
		return err
	}
	defer ac.Stop()
	close(ready)
	var n, flags uint32
	var data *byte
	for !c.stopping.Load() {
		status, err := windows.WaitForSingleObject(event, 2000)
		if err != nil {
			return err
		}
		if status == uint32(windows.WAIT_TIMEOUT) {
			return errors.New("麦克风无响应，请重新选择设备")
		}
		for !c.stopping.Load() {
			if err = in.GetNextPacketSize(&n); err != nil {
				return err
			}
			if n == 0 {
				break
			}
			if err = in.GetBuffer(&data, &n, &flags, nil, nil); err != nil {
				return err
			}
			var raw []byte
			if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT == 0 && data != nil {
				raw = unsafe.Slice(data, int(n)*cv.width*cv.channels)
			}
			cv.push(raw, int(n), c.frames)
			if err = in.ReleaseBuffer(n); err != nil {
				return err
			}
		}
	}
	return nil
}

// phase accumulates output time in rational steps of Rate/rate. Keep
// the previous sample and fractional phase across driver packets.
type converter struct {
	rate, channels, width int
	floating              bool
	phase, used           int
	prev                  float64
	frame                 Frame
}

func mixConverter(f *wca.WAVEFORMATEX) (converter, error) {
	tag := f.WFormatTag
	if tag == 0xfffe && f.CbSize >= 22 {
		subtype := *(*ole.GUID)(unsafe.Add(unsafe.Pointer(f), 24))
		switch subtype {
		case *ole.NewGUID("{00000003-0000-0010-8000-00AA00389B71}"):
			tag = 3
		case *ole.NewGUID("{00000001-0000-0010-8000-00AA00389B71}"):
			tag = 1
		}
	}
	cv := converter{rate: int(f.NSamplesPerSec), channels: int(f.NChannels), width: int(f.WBitsPerSample / 8), floating: tag == 3}
	valid := (tag == 3 && cv.width == 4) || (tag == 1 && cv.width >= 1 && cv.width <= 4)
	if !valid || cv.rate < 8000 || cv.channels == 0 || f.WBitsPerSample%8 != 0 || cv.channels*cv.width != int(f.NBlockAlign) {
		return cv, fmt.Errorf("unsupported microphone format (%d Hz, %d ch, %d bit, tag %x)", cv.rate, cv.channels, f.WBitsPerSample, tag)
	}
	return cv, nil
}

func (c *converter) sample(b []byte) float64 {
	switch c.width {
	case 1:
		return float64(int(b[0])-128) * 256
	case 2:
		return float64(int16(binary.LittleEndian.Uint16(b)))
	case 3:
		return float64(int32(b[0])<<8|int32(b[1])<<16|int32(b[2])<<24) / 65536
	default:
		v := binary.LittleEndian.Uint32(b)
		if c.floating {
			return float64(math.Float32frombits(v)) * 32768
		}
		return float64(int32(v)) / 65536
	}
}

func (c *converter) push(b []byte, n int, out chan<- Frame) {
	for range n {
		var x float64
		if b != nil {
			for range c.channels {
				x += c.sample(b)
				b = b[c.width:]
			}
			x /= float64(c.channels)
		}
		c.phase += Rate
		for c.phase >= c.rate {
			c.phase -= c.rate
			value := x + (c.prev-x)*float64(c.phase)/float64(Rate)
			c.frame[c.used] = int16(max(-32768, min(value, 32767)))
			c.used++
			if c.used == len(c.frame) {
				select {
				case out <- c.frame:
				default:
				} // never hold the driver buffer waiting for the network
				c.used = 0
			}
		}
		c.prev = x
	}
}
