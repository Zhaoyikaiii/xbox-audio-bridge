package kbm

import (
	"encoding/binary"
	"errors"
	"strings"
)

const CapsLock = 0x14

// The Windows Scancode Map has an eight-byte header, a count including the
// final zero, then little-endian (destination, source) scan code pairs.
func CtrlCapsSwapped(data []byte) bool {
	if len(data) < 24 || (len(data)-12)%4 != 0 {
		return false
	}
	read := binary.LittleEndian.Uint32
	if read(data[8:]) != uint32((len(data)-12)/4) || read(data[len(data)-4:]) != 0 {
		return false
	}
	var ctrl, caps bool
	for off := 12; off < len(data)-4; off += 4 {
		switch read(data[off:]) {
		case 0x001d003a:
			ctrl = true
		case 0x003a001d:
			caps = true
		}
	}
	return ctrl && caps
}

// KeyMap translates Windows VKs only after local controls have been checked.
// An empty entry is identity. Mappings are simultaneous, never recursive.
type KeyMap [256]uint8

func ParseKeyMap(spec string, swapped bool) (KeyMap, error) {
	var m KeyMap
	switch strings.ToLower(strings.TrimSpace(spec)) {
	case "", "auto":
		if !swapped {
			return m, nil
		}
		fallthrough
	case "swap":
		m[CapsLock], m[LeftCtrl] = LeftCtrl, CapsLock
	case "windows":
	case "ctrl":
		m[CapsLock] = LeftCtrl
	default:
		for _, rule := range strings.Split(spec, ",") {
			from, to, ok := strings.Cut(rule, "=")
			src, dst := mapKey(from), mapKey(to)
			if !ok || src == 0 || dst == 0 || m[src] != 0 {
				return KeyMap{}, errors.New("Xbox 按键映射无效，请使用 auto、windows、swap、ctrl 或 CapsLock=LeftCtrl 这样的映射，每个来源键只能出现一次")
			}
			m[src] = dst
		}
	}
	return m, nil
}

func mapKey(name string) uint8 {
	name = strings.TrimSpace(name)
	switch strings.ToLower(name) {
	case "leftctrl", "ctrl":
		return LeftCtrl
	case "leftshift", "shift":
		return LeftShift
	case "rightshift":
		return 0xa1
	case "leftalt", "alt":
		return 0xa4
	case "rightalt":
		return 0xa5
	}
	for vk, key := range keyNames {
		if strings.EqualFold(name, key) {
			return uint8(vk)
		}
	}
	return 0
}
