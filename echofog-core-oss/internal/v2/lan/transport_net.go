//go:build !ios && !plan9 && !js

package lan

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// NetTransport opens real UDP sockets: per interface and family one multicast listener on the
// feature port and one beacon socket on a fresh ephemeral port (§4.1). Every datagram of the
// feature leaves from the beacon socket, which is bound to one concrete interface address, so the
// source address in the tag is the one the listener observes. TTL and hop limit are 1 and
// multicast loop is off.
type NetTransport struct {
	// List lists the interfaces in place of the system, which Android does not let an application read.
	List func() ([]IfaceInfo, error)
	// Control gets every socket before it is bound: on Android it ties the socket to the Wi-Fi network.
	Control func(fd uintptr) error
}

// control is the socket hook: first, then the transport's Control.
func (t NetTransport) control(first func(string, string, syscall.RawConn) error) func(string, string, syscall.RawConn) error {
	if t.Control == nil {
		return first
	}
	return func(network, address string, c syscall.RawConn) error {
		if first != nil {
			if err := first(network, address, c); err != nil {
				return err
			}
		}
		var cerr error
		if err := c.Control(func(fd uintptr) { cerr = t.Control(fd) }); err != nil {
			return err
		}
		return cerr
	}
}

var virtualNames = []string{"docker", "veth", "br-", "virbr", "vethernet", "wsl", "vmnet", "vboxnet", "virtualbox", "vmware", "hyper-v", "lxc", "cni", "flannel", "podman", "bridge"}
var tunnelNames = []string{"tun", "tap", "wg", "utun", "ppp", "ipsec", "vpn", "tailscale", "zt", "wintun", "nordlynx"}

func hasAny(name string, subs []string) bool {
	n := strings.ToLower(name)
	for _, s := range subs {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// Interfaces lists the usable interfaces: one entry per interface and IP family (IPv4 primary
// address, IPv6 link-local address). The OS network type is not read here: it is NetworkUnknown. The network of the
// default route carries its identifier, so "auto" mode runs there once the user has marked it (§8).
func (t NetTransport) Interfaces() ([]IfaceInfo, error) {
	if t.List != nil {
		return t.List()
	}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []IfaceInfo
	gwLink, gwID, known := defaultNetwork()
	for _, ni := range ifs {
		base := IfaceInfo{
			Link: ni.Index, Name: ni.Name,
			Up:           ni.Flags&net.FlagUp != 0 && ni.Flags&net.FlagMulticast != 0,
			Loopback:     ni.Flags&net.FlagLoopback != 0,
			PointToPoint: ni.Flags&net.FlagPointToPoint != 0,
			Tunnel:       hasAny(ni.Name, tunnelNames),
			Virtual:      hasAny(ni.Name, virtualNames),
		}
		if known && ni.Index == gwLink {
			base.NetID = gwID
		}
		addrs, err := ni.Addrs()
		if err != nil {
			continue
		}
		var v4, ll netip.Addr
		var v4p, v6p []netip.Prefix
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			pfx, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ones, _ := ipn.Mask.Size()
			addr := pfx.Unmap()
			p := netip.PrefixFrom(addr, ones).Masked()
			switch {
			case addr.Is4() && !addr.IsLinkLocalUnicast():
				if !v4.IsValid() {
					v4 = addr
				}
				v4p = append(v4p, p)
			case addr.Is6() && addr.IsLinkLocalUnicast():
				if !ll.IsValid() {
					ll = addr
				}
			case addr.Is6():
				v6p = append(v6p, p)
			}
		}
		if v4.IsValid() {
			e := base
			e.Index, e.Iface = ni.Index*2, Iface{Index: ni.Index * 2, Addr: v4, Prefixes: v4p}
			out = append(out, e)
		}
		if ll.IsValid() {
			e := base
			e.Index = ni.Index*2 + 1
			e.Iface = Iface{Index: e.Index, Addr: ll, Zone: ni.Name, Prefixes: append([]netip.Prefix{netip.PrefixFrom(ll, 64).Masked()}, v6p...)}
			out = append(out, e)
		}
	}
	return out, nil
}

type netConn struct {
	t     NetTransport
	ifc   IfaceInfo
	ni    *net.Interface
	group netip.Addr

	mu      sync.Mutex
	handler func(Datagram)
	beacon  net.PacketConn
	live    []net.PacketConn // beacon sockets still open (the current one and the retiring ones)
	closers []net.PacketConn
	closed  bool
	wg      sync.WaitGroup
}

// Open binds the listener and the beacon socket for one interface entry.
func (t NetTransport) Open(ifc IfaceInfo) (Conn, error) {
	// a listed interface is not asked of the system again: joining a group needs its index only
	ni := &net.Interface{Index: ifc.link(), Name: ifc.Name}
	if t.List == nil {
		var err error
		if ni, err = net.InterfaceByIndex(ifc.link()); err != nil {
			return nil, err
		}
	}
	c := &netConn{ifc: ifc, ni: ni, t: t}
	if ifc.Addr.Is4() {
		c.group = netip.MustParseAddr(Group4)
	} else {
		c.group = netip.MustParseAddr(Group6)
	}
	if err := c.openListener(); err != nil {
		c.Close()
		return nil, err
	}
	if err := c.Rotate(); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *netConn) openListener() error {
	lc := net.ListenConfig{Control: c.t.control(reuseAddr)}
	if c.ifc.Addr.Is4() {
		pc, err := lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort("0.0.0.0", itoa(Port)))
		if err != nil {
			return err
		}
		c.track(pc, false)
		p := ipv4.NewPacketConn(pc)
		if err := p.JoinGroup(c.ni, &net.UDPAddr{IP: c.group.AsSlice()}); err != nil {
			return err
		}
		_ = p.SetControlMessage(ipv4.FlagInterface|ipv4.FlagDst, true) // not supported everywhere; the on-link test covers it
		c.wg.Add(1)
		go c.read4(p, pc, false)
		return nil
	}
	pc, err := lc.ListenPacket(context.Background(), "udp6", net.JoinHostPort("::", itoa(Port)))
	if err != nil {
		return err
	}
	c.track(pc, false)
	p := ipv6.NewPacketConn(pc)
	if err := p.JoinGroup(c.ni, &net.UDPAddr{IP: c.group.AsSlice()}); err != nil {
		return err
	}
	_ = p.SetControlMessage(ipv6.FlagInterface|ipv6.FlagDst, true)
	c.wg.Add(1)
	go c.read6(p, pc, false)
	return nil
}

func itoa(n int) string {
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func (c *netConn) track(pc net.PacketConn, beacon bool) {
	c.mu.Lock()
	c.closers = append(c.closers, pc)
	if beacon {
		c.beacon = pc
	}
	c.mu.Unlock()
}

func (c *netConn) deliver(from netip.AddrPort, unicast bool, local uint16, data []byte) {
	c.mu.Lock()
	h, closed := c.handler, c.closed
	c.mu.Unlock()
	if h != nil && !closed {
		h(Datagram{From: from, Unicast: unicast, Data: data, LocalPort: local})
	}
}

func (c *netConn) read4(p *ipv4.PacketConn, pc net.PacketConn, unicast bool) {
	defer c.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, cm, from, err := p.ReadFrom(buf)
		if err != nil {
			return
		}
		if cm != nil && cm.IfIndex != 0 && cm.IfIndex != c.ni.Index {
			continue
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		ap := ua.AddrPort()
		c.deliver(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()), unicast, localPort(pc), append([]byte(nil), buf[:n]...))
	}
}

func (c *netConn) read6(p *ipv6.PacketConn, pc net.PacketConn, unicast bool) {
	defer c.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, cm, from, err := p.ReadFrom(buf)
		if err != nil {
			return
		}
		if cm != nil && cm.IfIndex != 0 && cm.IfIndex != c.ni.Index {
			continue
		}
		ua, ok := from.(*net.UDPAddr)
		if !ok {
			continue
		}
		c.deliver(ua.AddrPort(), unicast, localPort(pc), append([]byte(nil), buf[:n]...))
	}
}

func (c *netConn) SetHandler(h func(Datagram)) {
	c.mu.Lock()
	c.handler = h
	c.mu.Unlock()
}

// Rotate opens a new beacon socket on a fresh ephemeral port bound to the interface address and
// retires the old one after 60 s (§4.1).
func (c *netConn) Rotate() error {
	var pc net.PacketConn
	var err error
	lc := net.ListenConfig{Control: c.t.control(nil)}
	if c.ifc.Addr.Is4() {
		pc, err = lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort(c.ifc.Addr.String(), "0"))
		if err == nil {
			p := ipv4.NewPacketConn(pc)
			_ = p.SetMulticastInterface(c.ni)
			if e := p.SetMulticastTTL(1); e != nil {
				pc.Close()
				return e
			}
			_ = p.SetMulticastLoopback(false)
			c.wg.Add(1)
			go c.read4(p, pc, true)
		}
	} else {
		pc, err = lc.ListenPacket(context.Background(), "udp6", net.JoinHostPort(c.ifc.Addr.String()+"%"+c.ni.Name, "0"))
		if err == nil {
			p := ipv6.NewPacketConn(pc)
			_ = p.SetMulticastInterface(c.ni)
			if e := p.SetMulticastHopLimit(1); e != nil {
				pc.Close()
				return e
			}
			_ = p.SetMulticastLoopback(false)
			c.wg.Add(1)
			go c.read6(p, pc, true)
		}
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	old := c.beacon
	c.beacon = pc
	c.live = append(c.live, pc)
	c.closers = append(c.closers, pc)
	c.mu.Unlock()
	if old != nil {
		time.AfterFunc(60*time.Second, func() {
			_ = old.Close()
			c.mu.Lock()
			c.live, c.closers = without(c.live, old), without(c.closers, old)
			c.mu.Unlock()
		})
	}
	return nil
}

// Send writes from the current beacon socket.
func (c *netConn) Send(o Out) error {
	c.mu.Lock()
	pc, closed := c.beacon, c.closed
	if o.ViaPort != 0 {
		for _, l := range c.live {
			if localPort(l) == o.ViaPort {
				pc = l
			}
		}
	}
	c.mu.Unlock()
	if closed || pc == nil {
		return errors.New("lan: closed")
	}
	var to *net.UDPAddr
	if o.Multicast {
		to = &net.UDPAddr{IP: c.group.AsSlice(), Port: Port}
		if c.ifc.Addr.Is6() {
			to.Zone = c.ni.Name
		}
	} else {
		to = net.UDPAddrFromAddrPort(o.To)
		if c.ifc.Zone != "" && o.To.Addr().Is6() && o.To.Addr().IsLinkLocalUnicast() {
			to.Zone = c.ifc.Zone
		}
	}
	_, err := pc.WriteTo(o.Data, to)
	return err
}

func (c *netConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	cl := c.closers
	c.closers = nil
	c.mu.Unlock()
	for _, pc := range cl {
		_ = pc.Close()
	}
	c.wg.Wait()
	return nil
}

func localPort(pc net.PacketConn) uint16 {
	if a, ok := pc.LocalAddr().(*net.UDPAddr); ok {
		return uint16(a.Port)
	}
	return 0
}

func without(l []net.PacketConn, x net.PacketConn) []net.PacketConn {
	out := l[:0]
	for _, p := range l {
		if p != x {
			out = append(out, p)
		}
	}
	return out
}
