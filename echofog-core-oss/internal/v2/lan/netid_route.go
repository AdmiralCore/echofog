//go:build !windows && !android && !ios && !plan9 && !js

package lan

import (
	"net"
	"net/netip"

	"github.com/libp2p/go-netroute"
)

// defaultRoute is the interface of the default IPv4 route, its gateway and the source address.
func defaultRoute() (link int, gw, src netip.Addr, dev string, ok bool) {
	r, err := netroute.New()
	if err != nil {
		return 0, gw, src, "", false
	}
	ifc, g, s, err := r.Route(net.IPv4zero)
	if err != nil || ifc == nil {
		return 0, gw, src, "", false
	}
	if gw, ok = netip.AddrFromSlice(g); !ok {
		return 0, gw, src, "", false
	}
	if src, ok = netip.AddrFromSlice(s); !ok {
		src = netip.IPv4Unspecified()
	}
	return ifc.Index, gw.Unmap(), src.Unmap(), ifc.Name, true
}
