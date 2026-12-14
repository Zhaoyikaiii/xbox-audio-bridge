package rtc

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"

	"github.com/pion/webrtc/v4"
)

// xHome can prefix candidates with "a=". Pion expects just "candidate:".
// Only 2001:0000::/32 carries a Teredo mapping, not all 2001:: addresses.
func expandICE(remote []webrtc.ICECandidateInit) []webrtc.ICECandidateInit {
	var lan, other, mapped []webrtc.ICECandidateInit
	for _, c := range remote {
		c.Candidate = strings.TrimPrefix(strings.TrimSpace(c.Candidate), "a=")
		f := strings.Fields(c.Candidate)
		if len(f) < 8 || !strings.EqualFold(f[2], "udp") {
			continue
		}
		ip, err := netip.ParseAddr(f[4])
		if err == nil && ip.IsPrivate() {
			lan = append(lan, c)
			continue
		}
		other = append(other, c)
		if err != nil || !ip.Is6() {
			continue
		}
		b := ip.As16()
		if binary.BigEndian.Uint32(b[:]) != 0x20010000 {
			continue
		}
		v4 := netip.AddrFrom4([4]byte{^b[12], ^b[13], ^b[14], ^b[15]})
		port := ^binary.BigEndian.Uint16(b[10:12])
		for i, n := range []uint16{9002, port} {
			if n == 0 || (i == 1 && port == 9002) {
				continue
			}
			v := c
			v.Candidate = fmt.Sprintf("candidate:%d 1 UDP 1 %s %d typ host", 10+i, v4, n)
			mapped = append(mapped, v)
		}
	}
	return append(append(lan, other...), mapped...)
}
