package reality2

import (
	"net"
	"net/netip"
	"testing"
)

type proxyAddr struct{ ip net.IP }

func (proxyAddr) Network() string           { return "tcp" }
func (proxyAddr) String() string            { return "proxy" }
func (a proxyAddr) LimitAddr() *net.TCPAddr { return &net.TCPAddr{IP: a.ip} }

type addrConn struct {
	net.Conn
	a net.Addr
}

func (c addrConn) RemoteAddr() net.Addr { return c.a }

// A connection whose address is not its caller's is still counted under the address it names for
// the limits.
func TestTheLimitPerAddressCountsAProxy(t *testing.T) {
	l := &TCPListener{cfg: TCPListenerConfig{MaxPerAddr: 1}, perAddr: map[netip.Addr]int{}}
	c := addrConn{a: proxyAddr{net.IPv4(192, 0, 2, 1)}}
	release := l.reserve(c)
	if release == nil {
		t.Fatal("the first was refused")
	}
	if l.reserve(c) != nil {
		t.Fatal("the second of one source got in")
	}
	release()
	if l.reserve(c) == nil {
		t.Fatal("the slot did not come back")
	}
}
