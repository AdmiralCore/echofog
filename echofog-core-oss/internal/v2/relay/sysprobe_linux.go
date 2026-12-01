//go:build linux

package relay

import (
	"os"
	"strconv"
	"strings"
)

// UDPBufErrors reads RcvbufErrors and SndbufErrors of the Udp line of /proc/net/snmp.
func (systemProbe) UDPBufErrors() (rcv, snd uint64, ok bool) {
	b, err := os.ReadFile("/proc/net/snmp")
	if err != nil {
		return 0, 0, false
	}
	var names []string
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "Udp:" {
			continue
		}
		if names == nil {
			names = f
			continue
		}
		for i, n := range names {
			if i >= len(f) {
				break
			}
			v, err := strconv.ParseUint(f[i], 10, 64)
			if err != nil {
				continue
			}
			switch n {
			case "RcvbufErrors":
				rcv, ok = v, true
			case "SndbufErrors":
				snd = v
			}
		}
		return rcv, snd, ok
	}
	return 0, 0, false
}
