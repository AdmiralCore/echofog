//go:build windows

package lan

import (
	"encoding/binary"
	"net"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// defaultRoute is the interface of the default IPv4 route, its gateway and the source address, as the system itself
// has them: it names the interface, and the gateway is read from that adapter.
func defaultRoute() (link int, gw, src netip.Addr, dev string, ok bool) {
	var best uint32
	if windows.GetBestInterfaceEx(&windows.SockaddrInet4{}, &best) != nil {
		return 0, gw, src, "", false
	}
	size := uint32(15 << 10)
	var buf []byte
	for range 3 {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0,
			(*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			break
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return 0, gw, src, "", false
		}
		buf = nil
	}
	if buf == nil {
		return 0, gw, src, "", false
	}
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.IfIndex != best || a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			if v4, isV4 := netip.AddrFromSlice(g.Address.IP().To4()); isV4 {
				gw = v4
				break
			}
		}
		src = netip.IPv4Unspecified()
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if v4, isV4 := netip.AddrFromSlice(u.Address.IP().To4()); isV4 {
				src = v4
				break
			}
		}
		return int(best), gw, src, "", gw.IsValid()
	}
	return 0, gw, src, "", false
}

var procSendARP = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SendARP")

// gatewayMAC asks the system for the gateway's hardware address; it answers from its ARP cache when it can.
func gatewayMAC(gw, src netip.Addr, _ string) net.HardwareAddr {
	if procSendARP.Find() != nil {
		return nil
	}
	// SendARP takes IPv4 addresses as they lie in memory: the first octet in the lowest byte.
	addr := func(a netip.Addr) uintptr {
		if !a.Is4() {
			return 0
		}
		b := a.As4()
		return uintptr(binary.LittleEndian.Uint32(b[:]))
	}
	var mac [8]byte
	size := uint32(len(mac))
	r, _, _ := procSendARP.Call(addr(gw), addr(src), uintptr(unsafe.Pointer(&mac[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 || size == 0 || size > uint32(len(mac)) {
		return nil
	}
	return net.HardwareAddr(mac[:size])
}
