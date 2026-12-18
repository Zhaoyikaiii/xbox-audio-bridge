//go:build windows && (amd64 || arm64)

package rtc

// Decode only during a user-requested power operation. Use the inbox H.264
// MFT and inspect the luma plane in memory. No frame is saved or displayed.
import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	mfplat          = windows.NewLazySystemDLL("mfplat.dll")
	mfStartup       = mfplat.NewProc("MFStartup")
	mfShutdown      = mfplat.NewProc("MFShutdown")
	createMediaType = mfplat.NewProc("MFCreateMediaType")
	createSample    = mfplat.NewProc("MFCreateSample")
	createBuffer    = mfplat.NewProc("MFCreateMemoryBuffer")
	createDecoder   = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

	clsH264      = mediaGUID("62CE7E72-4C71-4D20-B15D-452831A87D9D")
	iidTransform = mediaGUID("BF94C121-5B05-4E6F-8000-BA598961414D")
	majorType    = mediaGUID("48EBA18E-F8C9-4687-BF11-0A74C9F96A8F")
	subType      = mediaGUID("F7E34C9A-42E8-4714-B74B-CB29D72C35E5")
	frameSize    = mediaGUID("1652C33D-D6B2-4012-B834-72030849A37D")
	frameRate    = mediaGUID("C459A2E8-3D2C-4E44-B132-FEE5156C7BB0")
	interlace    = mediaGUID("E2724BB8-E676-4806-B4B2-A8D6EFB44CCD")
	strideKey    = mediaGUID("644B4E48-1E02-4516-B0EB-C01CA9D49AC6")
	videoType    = mediaGUID("73646976-0000-0010-8000-00AA00389B71")
	h264Type     = mediaGUID("34363248-0000-0010-8000-00AA00389B71")
	nv12Type     = mediaGUID("3231564E-0000-0010-8000-00AA00389B71")
)

func mediaGUID(id string) windows.GUID {
	g, err := windows.GUIDFromString("{" + id + "}")
	if err != nil {
		panic(err)
	}
	return g
}

// Method indices in the Windows SDK's IMFTransform, IMFAttributes,
// IMFSample and IMFMediaBuffer vtables. Every interface extends IUnknown.
type mfObject struct{ vtbl *[47]uintptr }

//go:uintptrescapes
func (o *mfObject) call(slot int, args ...uintptr) uint32 {
	hr, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(hr)
}
func (o *mfObject) release() {
	if o != nil {
		o.call(2)
	}
}
func mediaFail(stage string, hr uint32) error { return fmt.Errorf("video %s (0x%08x)", stage, hr) }

type menuDecoder struct {
	mft                         *mfObject
	width, height, stride, size int
	timestamp                   uintptr
}

// The caller owns a locked OS thread for the entire decoder lifetime.
func openMenuDecoder() (*menuDecoder, error) {
	for _, p := range []*windows.LazyProc{mfStartup, mfShutdown, createMediaType, createSample, createBuffer, createDecoder} {
		if p.Find() != nil {
			return nil, fmt.Errorf("Windows video decoder unavailable")
		}
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != syscall.Errno(1) {
		return nil, err
	}
	if hr, _, _ := mfStartup.Call(0x20070, 1); int32(hr) < 0 {
		windows.CoUninitialize()
		return nil, mediaFail("startup", uint32(hr))
	}
	d := &menuDecoder{}
	if err := d.init(); err != nil {
		d.close()
		return nil, err
	}
	return d, nil
}

func (d *menuDecoder) close() {
	d.mft.release()
	mfShutdown.Call()
	windows.CoUninitialize()
}

func (d *menuDecoder) init() error {
	hr, _, _ := createDecoder.Call(uintptr(unsafe.Pointer(&clsH264)), 0, 1, uintptr(unsafe.Pointer(&iidTransform)), uintptr(unsafe.Pointer(&d.mft)))
	if int32(hr) < 0 {
		return mediaFail("create", uint32(hr))
	}
	var attr *mfObject
	if d.mft.call(8, uintptr(unsafe.Pointer(&attr))) == 0 && attr != nil {
		lowLatency := mediaGUID("9c27891a-ed7a-40e1-88e8-b22727a024ee")
		attr.call(21, uintptr(unsafe.Pointer(&lowLatency)), 1)
		attr.release()
	}
	var input *mfObject
	if hr, _, _ := createMediaType.Call(uintptr(unsafe.Pointer(&input))); int32(hr) < 0 {
		return mediaFail("input", uint32(hr))
	}
	defer input.release()
	// IMFAttributes::SetGUID / SetUINT64 / SetUINT32. The stream may
	// renegotiate size after the first sequence parameter set.
	input.call(24, uintptr(unsafe.Pointer(&majorType)), uintptr(unsafe.Pointer(&videoType)))
	input.call(24, uintptr(unsafe.Pointer(&subType)), uintptr(unsafe.Pointer(&h264Type)))
	input.call(22, uintptr(unsafe.Pointer(&frameSize)), 1280<<32|720)
	input.call(22, uintptr(unsafe.Pointer(&frameRate)), 60<<32|1)
	input.call(21, uintptr(unsafe.Pointer(&interlace)), 2)
	if h := d.mft.call(15, 0, uintptr(unsafe.Pointer(input)), 0); h != 0 {
		return mediaFail("input type", h)
	}
	if err := d.outputType(); err != nil {
		return err
	}
	d.mft.call(23, 0x10000000, 0) // MFT_MESSAGE_NOTIFY_BEGIN_STREAMING
	d.mft.call(23, 0x10000003, 0) // MFT_MESSAGE_NOTIFY_START_OF_STREAM
	return nil
}

func (d *menuDecoder) outputType() error {
	for idx := uintptr(0); idx < 32; idx++ {
		var typ *mfObject
		if h := d.mft.call(14, 0, idx, uintptr(unsafe.Pointer(&typ))); h != 0 {
			return mediaFail("output type", h)
		}
		var format windows.GUID
		typ.call(10, uintptr(unsafe.Pointer(&subType)), uintptr(unsafe.Pointer(&format)))
		if format != nv12Type {
			typ.release()
			continue
		}
		defer typ.release()
		if h := d.mft.call(16, 0, uintptr(unsafe.Pointer(typ)), 0); h != 0 {
			return mediaFail("NV12", h)
		}
		var size uint64
		var stride uint32
		typ.call(8, uintptr(unsafe.Pointer(&frameSize)), uintptr(unsafe.Pointer(&size)))
		typ.call(7, uintptr(unsafe.Pointer(&strideKey)), uintptr(unsafe.Pointer(&stride)))
		d.width, d.height, d.stride = int(size>>32), int(uint32(size)), int(stride)
		if d.stride == 0 {
			d.stride = d.width
		}
		var info struct{ flags, bytes, alignment uint32 }
		if h := d.mft.call(7, 0, uintptr(unsafe.Pointer(&info))); h != 0 {
			return mediaFail("output info", h)
		}
		if d.width < 640 || d.height < 360 || d.width > 1920 || d.height > 1088 || d.stride < d.width || d.stride > 4096 || info.bytes > 16<<20 {
			return fmt.Errorf("unsupported video geometry")
		}
		d.size = max(int(info.bytes), d.stride*((d.height+15)&^15)*3/2)
		return nil
	}
	return fmt.Errorf("no NV12 decoder output")
}

func videoSample(capacity int, data []byte) (*mfObject, error) {
	var buf, sample *mfObject
	if h, _, _ := createBuffer.Call(uintptr(capacity), uintptr(unsafe.Pointer(&buf))); int32(h) < 0 {
		return nil, mediaFail("buffer", uint32(h))
	}
	defer buf.release()
	if len(data) > 0 {
		var dst *byte
		if h := buf.call(3, uintptr(unsafe.Pointer(&dst)), 0, 0); h != 0 {
			return nil, mediaFail("input buffer", h)
		}
		copy(unsafe.Slice(dst, len(data)), data)
		buf.call(4)
		buf.call(6, uintptr(len(data)))
	}
	if h, _, _ := createSample.Call(uintptr(unsafe.Pointer(&sample))); int32(h) < 0 {
		return nil, mediaFail("sample", uint32(h))
	}
	if h := sample.call(42, uintptr(unsafe.Pointer(buf))); h != 0 {
		sample.release()
		return nil, mediaFail("attach", h)
	}
	return sample, nil
}

func (d *menuDecoder) decode(frame []byte, observe func(menuImage)) error {
	in, err := videoSample(len(frame), frame)
	if err != nil {
		return err
	}
	defer in.release()
	in.call(36, d.timestamp)
	in.call(38, 166667)
	d.timestamp += 166667
	if h := d.mft.call(24, 0, uintptr(unsafe.Pointer(in)), 0); h != 0 {
		return mediaFail("submit", h)
	}
	for i := 0; i < 16; i++ {
		more, err := d.receive(observe)
		if err != nil || !more {
			return err
		}
	}
	return fmt.Errorf("unexpected decoder output count")
}

func (d *menuDecoder) receive(observe func(menuImage)) (bool, error) {
	sample, err := videoSample(d.size, nil)
	if err != nil {
		return false, err
	}
	defer sample.release()
	out := struct {
		stream uint32
		sample *mfObject
		status uint32
		events *mfObject
	}{sample: sample}
	var status uint32
	h := d.mft.call(25, 0, 1, uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&status)))
	out.events.release()
	switch h {
	case 0xc00d6d72:
		return false, nil // MF_E_TRANSFORM_NEED_MORE_INPUT
	case 0xc00d6d61:
		return true, d.outputType()
	case 0:
	default:
		return false, mediaFail("decode", h)
	}
	var buf *mfObject
	if h = sample.call(41, uintptr(unsafe.Pointer(&buf))); h != 0 {
		return false, mediaFail("plane", h)
	}
	defer buf.release()
	var src *byte
	var n uint32
	if h = buf.call(3, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&n))); h != 0 {
		return false, mediaFail("lock", h)
	}
	defer buf.call(4)
	if src == nil || int(n) < d.stride*d.height {
		return false, fmt.Errorf("invalid luma plane")
	}
	observe(menuImage{unsafe.Slice(src, d.stride*d.height), d.width, d.height, d.stride})
	return true, nil
}
