//go:build windows

package node

import (
	"net"

	"golang.org/x/sys/windows"
)

// ifHardwareInterface is the bit of MIB_IF_ROW2.InterfaceAndOperStatusFlags Windows sets for an
// adapter that is a device: the ones Hyper-V, WSL, VirtualBox or a VPN add do not have it, although
// many of them call themselves ethernet.
const ifHardwareInterface = 1

func adapterKindOf(ifi net.Interface) adapterKind {
	row := windows.MibIfRow2{InterfaceIndex: uint32(ifi.Index)}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row); err != nil {
		return adapterUnknown
	}
	switch {
	case row.InterfaceAndOperStatusFlags&ifHardwareInterface != 0:
		return adapterHardware
	case row.Type == windows.IF_TYPE_PPP:
		return adapterPPP
	}
	return adapterVirtual
}
