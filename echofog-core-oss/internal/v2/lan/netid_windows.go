//go:build windows

package lan

import (
	"encoding/binary"
	"net"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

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
