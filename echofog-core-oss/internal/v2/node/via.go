package node

import (
	"net"
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Over what a session sends, as the connection report names it. ViaLAN is a direct path to a contact found on a
// network the user marked, at an address of that network.
const (
	ViaLAN    = "lan"
	ViaDirect = "direct"
	ViaRelay  = "relay"
)

// viaNow looks at the path in use: a session may start through a relay and move to a direct path.
func (r *Runtime) viaNow(peer DeviceID, est *session.Established) string {
	kind, at := est.Kind, est.Remote.Addr()
	if est.Session != nil {
		if id, k, ok := est.Session.ActivePath(); ok {
			kind = k
			if a := r.pathAddr(est.Session, id); a.IsValid() {
				at = a
			}
		}
	}
	if kind == mux.PathRelay {
		return ViaRelay
	}
	if l := r.lanFeature.Load(); l != nil && l.onOwnNetwork(peer, at) {
		return ViaLAN
	}
	return ViaDirect
}

// pathAddr is the address of the far end of a path: what its carrier names, else what this node dialed to open it (a
// dialed noise3 carrier names nothing). The zero value when neither is known.
func (r *Runtime) pathAddr(s *mux.Session, id uint64) netip.Addr {
	c, ok := s.CarrierOfPath(id)
	if !ok {
		return netip.Addr{}
	}
	if ra, ok := c.(interface{ RemoteAddr() net.Addr }); ok && ra.RemoteAddr() != nil {
		if p, err := netip.ParseAddrPort(ra.RemoteAddr().String()); err == nil {
			return p.Addr()
		}
	}
	r.pathsMu.Lock()
	host := r.pathPairs[pathKey{sid: s.SID(), id: id}].pair.Host
	r.pathsMu.Unlock()
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a
}

// noteOwnNetworks keeps the prefixes of the marked networks for onOwnNetwork; it runs after every tick.
func (l *LAN) noteOwnNetworks() {
	var nets []netip.Prefix
	for _, ifc := range l.mgr.MarkedInterfaces() {
		nets = append(nets, ifc.Prefixes...)
	}
	l.nearMu.Lock()
	l.ownNets = nets
	l.nearMu.Unlock()
}

// onOwnNetwork says that discovery found the device and the address is of a marked network. Status calls it, and the
// application asks for the status while it reads the settings of this feature: it must not ask the manager anything,
// which asks those settings under its own lock. It reads what the last tick left.
func (l *LAN) onOwnNetwork(peer DeviceID, at netip.Addr) bool {
	l.nearMu.Lock()
	defer l.nearMu.Unlock()
	return l.ownAddrLocked(peer, at)
}

// ownAddrLocked is onOwnNetwork with nearMu held.
func (l *LAN) ownAddrLocked(peer DeviceID, at netip.Addr) bool {
	if l.near[peer] == nil || !at.IsValid() {
		return false
	}
	at = at.Unmap().WithZone("")
	for _, p := range l.ownNets {
		if p.Contains(at) {
			return true
		}
	}
	return false
}
