package rtc

import (
	"bytes"
	"testing"
)

// A synthetic menu, without storing an Xbox screenshot or user information.
func testPowerMenu() menuImage {
	m := menuImage{bytes.Repeat([]byte{235}, 1280*720), 1280, 720, 1280}
	for y, row := range powerLabel {
		for x, v := range row {
			if v != '#' {
				continue
			}
			col := 122 + x
			if x >= 22 {
				col = 173 + x - 22
			}
			m.pixels[(279+y)*m.stride+col] = 41
		}
	}
	return m
}

func drawFocus(m menuImage, x0, y0, x1, y1 int) {
	for x := x0; x <= x1; x++ {
		m.pixels[y0*m.stride+x] = 100
		m.pixels[y1*m.stride+x] = 100
	}
	for y := y0; y <= y1; y++ {
		m.pixels[y*m.stride+x0] = 100
		m.pixels[y*m.stride+x1] = 100
	}
}
func TestMenuFocus(t *testing.T) {
	for _, tc := range []struct {
		x0, y0, x1, y1 int
		want           menuFocus
	}{
		{84, 497, 293, 566, menuClose},
		{84, 341, 429, 437, menuStopStream},
		{84, 242, 429, 338, menuTurnOff},
		{431, 242, 777, 338, menuUnknown},
		{780, 242, 1126, 338, menuUnknown},
	} {
		m := testPowerMenu()
		drawFocus(m, tc.x0, tc.y0, tc.x1, tc.y1)
		if got := m.focus(); got != tc.want {
			t.Fatalf("focus %+v got %d", tc, got)
		}
	}
	for _, variant := range []string{"ambiguous", "wrong label", "wrong icon", "no video", "wrong size", "no highlight", "missing tile"} {
		t.Run(variant, func(t *testing.T) {
			m := testPowerMenu()
			if variant != "no highlight" {
				drawFocus(m, 84, 242, 429, 338)
			}
			switch variant {
			case "ambiguous":
				drawFocus(m, 84, 341, 429, 437)
			case "wrong label", "wrong icon":
				start, end := 173, 244
				if variant == "wrong icon" {
					start, end = 122, 144
				}
				for y := 279; y < 301; y++ {
					for x := start; x < end; x++ {
						m.pixels[y*m.stride+x] = 230
					}
				}
			case "no video":
				m.pixels = nil
			case "wrong size":
				m.width = 1920
			case "missing tile":
				m.pixels[309*m.stride+1078] = 10
			}
			if m.focus() != menuUnknown {
				t.Fatal("accepted unverifiable selection")
			}
		})
	}
}
