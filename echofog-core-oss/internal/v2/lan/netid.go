//go:build !android && !ios && !plan9 && !js

package lan

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/netip"
	"strings"
)

// A network is known by the hardware address of its default gateway: the same router is the same network, and two
// routers that both call themselves 192.168.1.1 are not. Only a hash of it is kept (auto-lan.md §8).

// networkID is the identifier of the network behind the gateway with this hardware address; "" without one.
func networkID(mac net.HardwareAddr) string {
	if len(mac) == 0 {
		return ""
	}
	sum := sha256.Sum256(append([]byte("echofog/lan/network\x00"), mac...))
	return hex.EncodeToString(sum[:16])
}

// arpLookup reads the hardware address of ip on the interface dev from a table in the form of Linux's
// /proc/net/arp; nil when there is no complete entry.
func arpLookup(table string, ip netip.Addr, dev string) net.HardwareAddr {
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] != ip.String() || f[5] != dev || f[2] == "0x0" {
			continue
		}
		if mac, err := net.ParseMAC(f[3]); err == nil {
			return mac
		}
	}
	return nil
}

// defaultNetwork is the interface of the default IPv4 route and the identifier of its network; ok is false when
// there is no such route or the gateway's hardware address cannot be read.
func defaultNetwork() (link int, id string, ok bool) {
	link, gw, src, dev, found := defaultRoute()
	if !found || !gw.Is4() || gw.IsUnspecified() {
		return 0, "", false
	}
	id = networkID(gatewayMAC(gw, src, dev))
	return link, id, id != ""
}
