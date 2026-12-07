package node_test

import (
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

type countTransport struct{ opens, lists atomic.Int32 }

func (c *countTransport) Interfaces() ([]lan.IfaceInfo, error) {
	c.lists.Add(1)
	a := netip.MustParseAddr("192.168.7.10")
	return []lan.IfaceInfo{{Iface: lan.Iface{Index: 1, Addr: a, Prefixes: []netip.Prefix{netip.PrefixFrom(a, 24).Masked()}}, Name: "eth0", Up: true, Network: lan.NetworkPrivate}}, nil
}
func (c *countTransport) Open(lan.IfaceInfo) (lan.Conn, error) { c.opens.Add(1); return nil, errNoSock }

var errNoSock = &sockErr{}

type sockErr struct{}

func (*sockErr) Error() string { return "no sockets in this test" }

// R13 at the node: a node whose contacts have no bound hs key opens nothing; anonymous and strict never list interfaces.
func TestLANNodeOpensNothingWithoutContactsOrInHardOffModes(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, cards.Hidden, false, nil, nil)
	for name, st := range map[string]lan.Settings{
		"no bound contact": {Mode: lan.ModeOn},
		"anonymous":        {Mode: lan.ModeOn, Anonymous: true},
		"strict":           {Mode: lan.ModeOn, Strict: true},
		"off":              {Mode: lan.ModeOff},
	} {
		st := st
		tr := &countTransport{}
		l, err := n.rt.StartLAN(node.LANOptions{
			Contacts:  func() []node.LANContact { return []node.LANContact{{Device: node.DeviceID{9}}} },
			Settings:  func() lan.Settings { return st },
			Transport: tr,
		})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, 3*time.Second, "lan state", func() bool { s := l.State(); return s.State == "off" || s.State == "locked" })
		l.Stop()
		if tr.opens.Load() != 0 {
			t.Fatalf("%s: %d sockets opened", name, tr.opens.Load())
		}
		if (name == "anonymous" || name == "strict") && tr.lists.Load() != 0 {
			t.Fatalf("%s: interfaces were even listed", name)
		}
	}
}

func TestLANStopIsIdempotent(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, cards.Hidden, false, nil, nil)
	l, err := n.rt.StartLAN(node.LANOptions{
		Contacts: func() []node.LANContact { return nil },
		Settings: func() lan.Settings { return lan.Settings{Mode: lan.ModeOff} },
	})
	if err != nil {
		t.Fatal(err)
	}
	l.Stop()
	l.Stop()
}
