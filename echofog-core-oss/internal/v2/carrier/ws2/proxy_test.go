package ws2

import (
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func fromProxy(source string, headers ...string) *http.Request {
	r, _ := http.NewRequest(http.MethodGet, "http://x/", nil)
	r.RemoteAddr = source
	for _, h := range headers {
		r.Header.Add("CF-Connecting-IP", h)
	}
	return r
}

// A header that does not name one usable address leaves the caller without an address; the limits
// of the listener still count the connection's source. The finding is told once a minute.
func TestClientAddressIsOneUsableAddressFromATrustedProxy(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	told := 0
	l := &Listener{cfg: Config{ClientIPHeader: "CF-Connecting-IP", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")},
		OnBadClientAddr: func(string) { told++ }, Now: func() time.Time { return now }}}
	for _, bad := range []string{"", "not an address", "198.51.100.1, 203.0.113.7", "203.0.113.7:443", "[2001:db8::1]", "fe80::1%eth0", "0.0.0.0", "127.0.0.1", "224.0.0.1", "fe80::1"} {
		a := l.clientAddr(fromProxy("192.0.2.1:5555", bad))
		p, ok := a.(ProxyAddr)
		if !ok || p.LimitAddr().IP.String() != "192.0.2.1" {
			t.Errorf("header %q: %T %v, want no caller's address and the source for the limits", bad, a, a)
		}
	}
	if told != 1 {
		t.Errorf("told %d times within a minute", told)
	}
	now = now.Add(time.Minute)
	l.clientAddr(fromProxy("192.0.2.1:5555", "junk"))
	if told != 2 {
		t.Errorf("told %d times after a minute", told)
	}
	// somebody else's word is not read, and is nothing to tell
	a := l.clientAddr(fromProxy("198.18.0.1:5555", "8.8.8.8"))
	if p, ok := a.(ProxyAddr); !ok || p.LimitAddr().IP.String() != "198.18.0.1" {
		t.Errorf("an untrusted source: %T %v", a, a)
	}
	if _, ok := netAddrIP(l.clientAddr(fromProxy("[::ffff:192.0.2.1]:5555", "8.8.8.8"))); !ok || told != 2 {
		t.Error("a trusted proxy seen as IPv4-mapped is not recognised")
	}
}

func netAddrIP(a net.Addr) (string, bool) {
	t, ok := a.(*net.TCPAddr)
	if !ok {
		return "", false
	}
	return t.IP.String(), true
}
