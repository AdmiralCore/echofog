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
	return parseUDPBufErrors(string(b))
}

// parseUDPBufErrors reads the two counters of the Udp lines of /proc/net/snmp; ok only when both
// are there: one the kernel does not tell is "no data", not 0.
func parseUDPBufErrors(snmp string) (rcv, snd uint64, ok bool) {
	var names []string
	var gotRcv, gotSnd bool
	for _, line := range strings.Split(snmp, "\n") {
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
				rcv, gotRcv = v, true
			case "SndbufErrors":
				snd, gotSnd = v, true
			}
		}
		if !gotRcv || !gotSnd {
			return 0, 0, false
		}
		return rcv, snd, true
	}
	return 0, 0, false
}
