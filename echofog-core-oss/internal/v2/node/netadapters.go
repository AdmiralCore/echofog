package node

import (
	"net"
	"net/netip"
)

// adapterKind is what an interface of the system can be to a device that wants to go out.
type adapterKind uint8

const (
	adapterUnknown  adapterKind = iota // the system cannot say
	adapterHardware                    // a card or a radio of the device
	adapterPPP                         // a link of the PPP kind: with PPPoE the address is there
	adapterVirtual                     // made by software: a hypervisor, a container, a tunnel
)

// adapter is an interface of the system as the question "is there a network" sees it.
type adapter struct {
	kind    adapterKind
	hasAddr bool // up, with an address that is neither loopback nor link-local
}

// networkAmong says whether the device has a network. The adapters software makes, those of a
// hypervisor, a container or a tunnel, keep their addresses when the Wi-Fi is gone, so an address
// on one of them is no network. Where the system shows no hardware adapter at all (inside a
// container, or when it cannot say) any address counts.
func networkAmong(list []adapter) bool {
	hardware := false
	for _, a := range list {
		hardware = hardware || a.kind == adapterHardware
	}
	for _, a := range list {
		if a.hasAddr && (!hardware || a.kind != adapterVirtual) {
			return true
		}
	}
	return false
}

// systemAdapters are the interfaces of the system but the loopback, with what each can be. The kind
// comes from what the system says about the interface, never from its name.
func systemAdapters() []adapter {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []adapter
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		out = append(out, adapter{kind: adapterKindOf(ifi),
			hasAddr: ifi.Flags&net.FlagUp != 0 && len(usableAddrs(ifi)) > 0})
	}
	return out
}

// usableAddrs are the addresses of an interface that can be a way out: neither loopback, link-local
// nor unspecified.
func usableAddrs(ifi net.Interface) []netip.Addr {
	addrs, err := ifi.Addrs()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipn.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if !ip.IsValid() || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, ip)
	}
	return out
}
