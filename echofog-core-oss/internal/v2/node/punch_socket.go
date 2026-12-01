package node

import (
	"net"
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/punch"
)

// PunchSocket is the PunchNetwork of a node without a listener (services.md §6.4).
type PunchSocket struct {
	// MapPort asks the home router to forward the port of the socket (UPnP, NAT-PMP, PCP).
	MapPort bool
	// Listen opens the socket (tests). Nil: UDP on a random port.
	Listen func() (net.PacketConn, error)
	// LocalAddrs are the private addresses offered behind one NAT. Nil: those of the interfaces.
	LocalAddrs func() []netip.Addr
}

// Ready says whether the node may ever punch from this socket.
func (p *PunchSocket) Ready() bool { return false }

// Net implements PunchNetwork.
func (p *PunchSocket) Net(DeviceID, punch.Role) punch.Net { return unavailableNet{} }
