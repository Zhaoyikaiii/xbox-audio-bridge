package tray

import (
	"math"
	"unsafe"

	"xboxpipe/internal/bridge"
)

type variant uint8

const (
	normal variant = iota
	dim
	muted
	live
	mutedLive
	faultIcon
	inputOffset
	iconCount = 2 * inputOffset
)

func iconFor(s bridge.State) variant {
	v := audioIcon(s)
	if s.KBMActive {
		return v + inputOffset
	}
	return v
}

func audioIcon(s bridge.State) variant {
	status := guideState(s)
	if status == bridge.Error {
		return faultIcon
	}
	if status != bridge.Connected {
		return dim
	}
	if s.MicActive {
		if s.Muted {
			return mutedLive
		}
		return live
	}
	if s.Muted {
		return muted
	}
	return normal
}

// Curved arms taper towards the lower rim. Supersample in premultiplied
// color space so that white edges stay clean over light and dark taskbars.
func emblem(x, y float64, v variant) uint32 {
	if v >= inputOffset {
		v -= inputOffset
		d := (x+.63)*(x+.63) + (y-.63)*(y-.63)
		if d < .044 {
			return 0x6bd5ff
		}
		if d < .081 {
			return 0x102330
		}
	}
	if v == live || v == mutedLive {
		d := (x-.63)*(x-.63) + (y-.63)*(y-.63)
		if d < .044 {
			return 0x64ffac
		}
		if d < .081 {
			return 0x10281e
		}
	}
	if x*x+y*y > 1 {
		return 0
	}
	bg := uint32(0x107c10)
	if v == dim {
		bg = 0x53585e
	}
	if v == faultIcon {
		bg = 0xc63231
	}
	if v == muted || v == mutedLive {
		bg = 0x545c62
	}
	x = math.Abs(x)
	// x is measured from the symmetry axis. The top is a shallow arch,
	// the legs flare outward along the surface of the sphere.
	if y < -.32 {
		t := (-.32 - y) / .46
		if t <= 1 && math.Abs(x-(.03+.28*t+.34*t*t)) < .193*(1-t*t)+.019 {
			return 0xffffff
		}
	} else {
		t := (y + .32) / 1.075
		if t <= 1 && math.Abs(x-(.03+1.08*t-.445*t*t)) < .193*(1-t*t)+.019 {
			return 0xffffff
		}
	}
	return bg
}

// RT_ICON data is a bottom-up 32-bit DIB followed by a DWORD-aligned
// monochrome AND mask. CreateIconFromResourceEx copies it into an owned HICON.
func makeIcon(size int, v variant) (uintptr, error) {
	stride := (size + 31) / 32 * 4
	data := make([]byte, 40+4*size*size+stride*size)
	header := (*bitmapInfo)(unsafe.Pointer(&data[0]))
	*header = bitmapInfo{Size: 40, Width: int32(size), Height: int32(2 * size), Planes: 1, Bits: 32, ImageSize: uint32(4 * size * size)}
	mask := data[40+4*size*size:]
	const ss = 8
	for row := range size {
		for col := range size {
			var r, g, b, a int
			for sy := range ss {
				for sx := range ss {
					x := (float64(col*ss+sx)+.5)*2/float64(size*ss) - 1
					y := 1 - (float64(row*ss+sy)+.5)*2/float64(size*ss)
					rgb := emblem(x, y, v)
					if rgb == 0 {
						continue
					}
					a += 255
					r += int(rgb >> 16)
					g += int(rgb >> 8 & 255)
					b += int(rgb & 255)
				}
			}
			i := 40 + 4*(row*size+col)
			data[i], data[i+1], data[i+2], data[i+3] = byte(b/(ss*ss)), byte(g/(ss*ss)), byte(r/(ss*ss)), byte(a/(ss*ss))
			if a == 0 {
				mask[row*stride+col/8] |= 128 >> uint(col%8)
			}
		}
	}
	icon, _, err := createIcon.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, uintptr(size), uintptr(size), 0)
	if icon == 0 {
		return 0, err
	}
	return icon, nil
}
