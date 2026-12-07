//go:build !android && !ios && !plan9 && !js

package lan

import (
	"net/netip"
	"testing"
)

func TestGatewayMACFromTheARPTable(t *testing.T) {
	table := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.168.1.1      0x1         0x2         aa:bb:cc:00:11:22     *        wlan0\n" +
		"192.168.1.7      0x1         0x0         00:00:00:00:00:00     *        wlan0\n"
	if got := arpLookup(table, netip.MustParseAddr("192.168.1.1"), "wlan0"); got.String() != "aa:bb:cc:00:11:22" {
		t.Fatalf("got %q", got)
	}
	for _, c := range []struct{ ip, dev string }{{"192.168.1.1", "eth0"}, {"192.168.1.7", "wlan0"}, {"10.0.0.1", "wlan0"}} {
		if got := arpLookup(table, netip.MustParseAddr(c.ip), c.dev); got != nil {
			t.Fatalf("%s on %s: %q", c.ip, c.dev, got)
		}
	}
	a, b := networkID([]byte{1, 2, 3, 4, 5, 6}), networkID([]byte{1, 2, 3, 4, 5, 7})
	if len(a) != 32 || a == b || a != networkID([]byte{1, 2, 3, 4, 5, 6}) || networkID(nil) != "" {
		t.Fatalf("ids %q %q", a, b)
	}
}
