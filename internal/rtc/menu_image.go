package rtc

import "time"

type menuPacket struct {
	data     []byte
	received time.Time
}
type menuFeed struct{ packets chan menuPacket }

func (f *menuFeed) push(b []byte) {
	select {
	case f.packets <- menuPacket{append([]byte(nil), b...), time.Now()}:
	default: // Never block the RTP reader. Missing packets invalidate the frame.
	}
}

type menuImage struct {
	pixels                []byte
	width, height, stride int
}

type menuFocus uint8

const (
	menuUnknown menuFocus = iota
	menuClose
	menuStopStream
	menuTurnOff
)

// Luma mask for the power symbol and 关闭主机 at 720p. A different
// locale, scale, or layout must not result in an automatic A press.
// The left 22 columns are the icon and the next 71 are the label.
var powerLabel = [...]string{
	"...........#.................................................................................",
	"..........##.................................................................................",
	"..........##.................................................................................",
	".......#..##..............#.......##......#.....................##...........##..............",
	".....###..##..###.........##.....##.......##..##########.........##..........##...######.....",
	"....###...##...###.........##....##........##.........##.........##..........##...##..##.....",
	"...###....##.....##.....##############...#.......##....#..###############..######.##...#.....",
	"...##.....##......##....##############...#.......##....#........###........#####..##...#.....",
	"..##......##......##..........##.........#..#########..#.........##..........##...##...#.....",
	"..##......##.......##.........##.........#..##########.#.........#..........###...##...#.....",
	"..#........#.......##.........##.........#......###....#.........##.........####..##...#.....",
	".##................##..################..#.....####....#...##############...#####.##...##....",
	".##................##........###.........#....##.##....#...#############...####...#....#.....",
	".##................##........####........#...###.##....#.........##........#.##...#....#.....",
	"..#................##........##.##.......#..###..##....#.........#.........#.##...#....##.#..",
	"..##...............##.......##..###......#.##....##....#.........#...........##..##....#..##.",
	"..##..............##......###....###.....#.......##....#.........#...........##..##....#..#..",
	"...##.............##.....###......####...#....####....##.#################...##.##.....####..",
	"....##...........##....###..........###..#.........#####..################...##.##.....####..",
	"....###........###.......................#.........####......................#..#............",
	"......####..#####............................................................................",
	".......########..............................................................................",
}

func (m menuImage) focus() menuFocus {
	if m.width != 1280 || m.height != 720 || m.stride < m.width || len(m.pixels) < m.height*m.stride {
		return menuUnknown
	}
	// Require all three light tiles, the second row, and the footer. Match
	// both the pictogram and the text, not just the location of the focus.
	for _, p := range [][2]int{{99, 273}, {403, 308}, {721, 264}, {1078, 309}, {282, 389}, {112, 527}} {
		if m.pixels[p[1]*m.stride+p[0]] < 212 {
			return menuUnknown
		}
	}
	var symbol, label int
	for dy, row := range powerLabel {
		off := (279 + dy) * m.stride
		for x, want := range row {
			px := 122 + x
			if x >= 22 {
				px = 173 + x - 22
			}
			if (m.pixels[off+px] < 155) != (want == '#') {
				if x < 22 {
					symbol++
				} else {
					label++
				}
			}
		}
	}
	if symbol > 35 || label > 106 {
		return menuUnknown
	}
	// Every edge must have a continuous focus stroke. A single edge may
	// border a neighboring option, so never decide from one line alone.
	outline := func(left, top, right, bottom int) bool {
		edge := func(x0, y0, dx, dy int, vertical bool) bool {
			hits := 0
			for i := 1; i <= 12; i++ {
				x, y := x0+dx*i/13, y0+dy*i/13
				for j := -2; j <= 2; j++ {
					offset := j * m.stride
					if vertical {
						offset = j
					}
					if m.pixels[y*m.stride+x+offset] < 162 {
						hits++
						break
					}
				}
			}
			return hits >= 11
		}
		return edge(left, top, right-left, 0, false) && edge(left, bottom, right-left, 0, false) && edge(left, top, 0, bottom-top, true) && edge(right, top, 0, bottom-top, true)
	}
	focus := menuUnknown
	for _, r := range []struct {
		which              menuFocus
		right, top, bottom int
	}{
		{menuClose, 293, 497, 566}, {menuStopStream, 429, 341, 437}, {menuTurnOff, 429, 242, 338},
	} {
		if outline(84, r.top, r.right, r.bottom) {
			if focus != menuUnknown {
				return menuUnknown
			}
			focus = r.which
		}
	}
	return focus
}
