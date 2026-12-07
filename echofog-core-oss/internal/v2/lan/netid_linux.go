//go:build linux && !android

package lan

import (
	"net"
	"net/netip"
	"os"
)

func gatewayMAC(gw, _ netip.Addr, dev string) net.HardwareAddr {
	table, err := os.ReadFile("/proc/net/arp")
	if err != nil {
		return nil
	}
	return arpLookup(string(table), gw, dev)
}
