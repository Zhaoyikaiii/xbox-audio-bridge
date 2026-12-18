// Command icon builds desktop icon resources from the tray emblem.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"
	"path/filepath"

	"github.com/tc-hib/winres"
	"xboxpipe/internal/appicon"
)

func render(size int, inset float64) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	radius := float64(size) * (0.5 - inset)
	for row := range size {
		for col := range size {
			var alpha, white int
			for j := range ss {
				for i := range ss {
					x := (float64(col*ss+i) + .5 - float64(size*ss)/2) / (radius * ss)
					y := (float64(row*ss+j) + .5 - float64(size*ss)/2) / (radius * ss)
					if x*x+y*y <= 1 {
						alpha++
						if appicon.Mark(x, y) {
							white++
						}
					}
				}
			}
			ch := func(c int) uint8 { return uint8((white*255 + (alpha-white)*(c&255)) / (ss * ss)) }
			img.SetRGBA(col, row, color.RGBA{R: ch(appicon.Green >> 16), G: ch(appicon.Green >> 8), B: ch(appicon.Green), A: ch(255)})
		}
	}
	return img
}

func windowsIcon() error {
	var images []image.Image
	for _, size := range []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256} {
		images = append(images, render(size, 0))
	}
	icon, err := winres.NewIconFromImages(images)
	if err != nil {
		return err
	}
	var rs winres.ResourceSet
	if err := rs.SetIcon(winres.ID(1), icon); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := rs.WriteObject(&buf, winres.ArchAMD64); err != nil {
		return err
	}
	return os.WriteFile("internal/tray/rsrc_windows_amd64.syso", buf.Bytes(), 0644)
}

func macIcon() error {
	const dir = "dist/xboxpipe.iconset"
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	for _, size := range []int{16, 32, 128, 256, 512} {
		for scale := 1; scale <= 2; scale++ {
			suffix := ""
			if scale == 2 {
				suffix = "@2x"
			}
			name := fmt.Sprintf("icon_%dx%d%s.png", size, size, suffix)
			var buf bytes.Buffer
			if err := png.Encode(&buf, render(size*scale, 0.085)); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0644); err != nil {
				return err
			}
		}
	}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: icon windows|macos")
	}
	var err error
	switch os.Args[1] {
	case "windows":
		err = windowsIcon()
	case "macos":
		err = macIcon()
	default:
		log.Fatal("unknown platform")
	}
	if err != nil {
		log.Fatal(err)
	}
}
