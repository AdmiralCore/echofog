package mailbox

import (
	"fmt"
	"net/netip"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// depositor hands one deposit after another to a queue, each under a new key, as one who makes keys to get
// round the quota of a node would.
func depositor(t *testing.T, known *[32]byte) func(path mux.PathKind, remote string) uint32 {
	f := newFixture(t, func(c *Config) {
		c.Limits = &Limits{QuotaItemsPerDay: 2, QuotaFactor: 3}
		c.IsKnownAnchor = func(n [32]byte) bool { return known != nil && n == *known }
	})
	owner := f.peer(1)
	f.create(t, owner, 0, false, 0)
	n := 0
	return func(path mux.PathKind, remote string) uint32 {
		n++
		p := f.peer(2)
		p.Node, p.Path, p.Remote = [32]byte{100, byte(n)}, path, netip.AddrPort{}
		if remote != "" {
			p.Remote = netip.MustParseAddrPort(remote)
		}
		if known != nil && remote == "" && path == mux.PathDirect {
			p.Node = *known
		}
		st, _, err := f.srv.Deposit(p, Deposit{Req: 1, Queue: f.queue, Blob: []byte(fmt.Sprint("letter", n))})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
}

func stored(times int, deposit func() uint32) (n int) {
	for range times {
		if deposit() == StatusStored {
			n++
		}
	}
	return n
}

// New keys do not make a new quota: an address has the quota of three nodes on any path.
func TestNewKeysFromOneAddressShareTheQuotaOfTheAddress(t *testing.T) {
	for _, path := range []mux.PathKind{mux.PathDirect, mux.PathRelay} {
		deposit := depositor(t, nil)
		if n := stored(10, func() uint32 { return deposit(path, "192.0.2.7:4000") }); n != 6 {
			t.Errorf("path %v: %d letters from ten keys of one address, want 6", path, n)
		}
		if st := deposit(path, "198.51.100.7:4000"); st != StatusStored {
			t.Errorf("path %v: another address is refused with it: %d", path, st)
		}
	}
}

// Sessions whose address the relay cannot see share one wallet, and take nothing from those it can see.
func TestSessionsWithoutAnAddressShareOneWallet(t *testing.T) {
	anchor := [32]byte{9}
	deposit := depositor(t, &anchor)
	if n := stored(10, func() uint32 { return deposit(mux.PathRelay, "") }); n != 6 {
		t.Errorf("%d letters from ten keys without an address, want 6", n)
	}
	if st := deposit(mux.PathRelay, "192.0.2.7:4000"); st != StatusStored {
		t.Errorf("an address of its own is refused: %d", st)
	}
	if st := deposit(mux.PathDirect, ""); st != StatusStored { // the listed anchor
		t.Errorf("a listed anchor is held to the shared wallet: %d", st)
	}
}
