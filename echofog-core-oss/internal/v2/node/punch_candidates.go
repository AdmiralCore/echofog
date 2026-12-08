package node

import (
	"net/netip"
	"slices"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/lan"
)

// seenBy is the address the relay of a session's PEER_ADDR reports to see this node at. For punch
// candidates and the same-NAT test only, and only that relay's report counts: never one of the punch
// peer or of another node, and it decides neither the public address nor the own country
// (wire.md §7.2).
func (r *Runtime) seenBy(relayDevice [32]byte) (netip.Addr, bool) {
	if relayDevice == ([32]byte{}) {
		return netip.Addr{}, false
	}
	ap, ok := r.observer.ReportOf(relayDevice)
	if !ok {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

// socketCandidates are the addresses of a punch socket to offer to a peer, at most
// frame.MaxPunchAddrs (services.md §6.4): the address the relay sees the node at with the port of the
// socket, which is right behind a NAT that keeps ports; the forwarded address of a router mapping
// whose external IP is that same one; and the private addresses, only when the relay sees both ends
// at one IP.
func (r *Runtime) socketCandidates(peer DeviceID, port uint16, mapped []netip.AddrPort,
	local func() []netip.Addr) []netip.AddrPort {
	var relayDevice [32]byte
	var peerAddr netip.AddrPort
	r.relayc.mu.Lock()
	for sess, ps := range r.relayc.engines {
		if ps.est.Peer != nil && DeviceID(ps.est.Peer.DeviceID) == peer && !sess.GoingAway() {
			relayDevice, peerAddr = ps.relay, ps.peerAddr
			break
		}
	}
	r.relayc.mu.Unlock()

	var out []netip.AddrPort
	add := func(a netip.AddrPort) {
		if a.IsValid() && a.Port() != 0 && len(out) < frame.MaxPunchAddrs && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if seen, ok := r.seenBy(relayDevice); ok {
		add(netip.AddrPortFrom(seen, port))
		for _, m := range mapped {
			if m.Addr().Unmap() == seen {
				add(netip.AddrPortFrom(seen, m.Port()))
			}
		}
		if peerAddr.IsValid() && peerAddr.Addr().Unmap() == seen && local != nil {
			n := 0
			for _, a := range local() {
				if a = a.Unmap(); a.IsPrivate() && n < maxLANCandidates {
					add(netip.AddrPortFrom(a, port))
					n++
				}
			}
		}
	}
	if pub, ok := r.PublicAddr(); ok {
		add(netip.AddrPortFrom(pub.Unmap(), port))
	}
	return out
}

// localAddrs are the private addresses of this machine on real networks: those of the interfaces a
// local network may use (auto-lan.md), so not of a tunnel, a VPN or a virtual machine.
func (p *PunchSocket) localAddrs() []netip.Addr {
	if p.LocalAddrs != nil {
		return p.LocalAddrs()
	}
	ifs, err := (lan.NetTransport{}).Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, i := range ifs {
		if i.Up && !i.Loopback && !i.PointToPoint && !i.Tunnel && !i.Virtual && i.Addr.Is4() && i.Addr.IsPrivate() {
			out = append(out, i.Addr)
		}
	}
	return out
}
