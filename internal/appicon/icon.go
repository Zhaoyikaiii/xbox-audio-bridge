// Package appicon holds the shape used by the tray and both desktop icons.
package appicon

import "math"

const Green = 0x107c10

// Mark reports whether a point inside the unit circle is on a white arm.
// Coordinates are relative to the center, with y increasing downwards.
func Mark(x, y float64) bool {
	x = math.Abs(x)
	if y < -.32 {
		t := (-.32 - y) / .46
		return t <= 1 && math.Abs(x-(.03+.28*t+.34*t*t)) < .193*(1-t*t)+.019
	}
	t := (y + .32) / 1.075
	return t <= 1 && math.Abs(x-(.03+1.08*t-.445*t*t)) < .193*(1-t*t)+.019
}
