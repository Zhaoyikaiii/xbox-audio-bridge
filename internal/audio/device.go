package audio

import (
	"fmt"
	"strconv"
	"strings"
)

// Frame is one 20 ms mono Opus input frame. Channel sends copy the samples.
type Frame [Rate / 50]int16

type Device struct {
	Index    int
	Name, ID string
	Default  bool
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
