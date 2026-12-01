package node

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

// networkAmong says whether the device has a network.
func networkAmong(list []adapter) bool {
	for _, a := range list {
		if a.hasAddr {
			return true
		}
	}
	return false
}
