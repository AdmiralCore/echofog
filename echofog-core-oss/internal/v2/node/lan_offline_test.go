package node_test

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/lan"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

// localOnly dials the addresses of the test segment and nothing else: there is no internet.
type localOnly struct{ *lanDialer }

func (d localOnly) Dial(ctx context.Context, req carrier.DialRequest) (mux.Carrier, error) {
	if !strings.HasPrefix(req.Addr.GetHost(), "192.168.7.") {
		return nil, errors.New("no internet")
	}
	return d.lanDialer.Dial(ctx, req)
}

// Two contacts talk over the internet while the LAN has already found each of them. The internet goes:
// a letter written then arrives over the LAN within seconds, not with the next beacon.
func TestTheLANTakesOverWhenTheInternetSessionDies(t *testing.T) {
	t.Parallel()
	qa, qb := newCarrierQueue(), newCarrierQueue()
	var mu sync.Mutex
	var got []string
	mk := func(q *carrierQueue, d *lanDialer, port uint32) *testNode {
		reg := carrier.NewRegistry()
		reg.RegisterDialer(objects.SuiteNoise3, localOnly{d})
		return newTestNodeFull(t, cards.Visible, true, []carrier.Listener{q}, nil,
			func(c *cards.Config) { c.Listeners[0].Port = port },
			func(c *node.Config) {
				c.Registry, c.Chat = reg, true
				c.Country = func(netip.Addr) (string, bool) { return "", false }
				c.NetClass = rp.NetUnknown
				c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
					mu.Lock()
					got = append(got, in.Message.GetText())
					mu.Unlock()
					return nil
				}}
			})
	}
	a, b := mk(qa, &lanDialer{target: qb}, 4101), mk(qb, &lanDialer{target: qa}, 4102)
	a.start(t)
	b.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	// the session "through the internet"
	internet := memcarrier.NewQUIC()
	qb.push(internet.Server)
	if _, _, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: internet.Client}); err != nil {
		t.Fatalf("the first session: %v", err)
	}
	waitFor(t, 10*time.Second, "both sides", func() bool { return node.OpenSessions(b.rt) > 0 })
	for _, pr := range []struct{ rt, of *testNode }{{a, b}, {b, a}} {
		if err := pr.rt.rt.IngestPeerCard(mustOwn(t, pr.of)); err != nil {
			t.Fatal(err)
		}
	}
	has := func(text string) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			for _, g := range got {
				if g == text {
					return true
				}
			}
			return false
		}
	}
	send := func(text string) {
		if _, err := a.rt.Chat().Send(ctx, [32]byte(b.id.NodeID), &chatpb.PersonalMessageProto{Text: text, Timestamp: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
	}
	send("online")
	waitFor(t, 20*time.Second, "the letter over the internet", has("online"))

	seg := &segment{conns: map[netip.AddrPort]*segConn{}}
	start := func(n, other *testNode, ip string, slot uint16) *node.LAN {
		addr := netip.MustParseAddr(ip)
		l, err := n.rt.StartLAN(node.LANOptions{
			Contacts: func() []node.LANContact { return []node.LANContact{{Device: other.id.DeviceID, Active: time.Now()}} },
			Settings: func() lan.Settings { return lan.Settings{Mode: lan.ModeOn} },
			Transport: &segTransport{seg: seg, slot: slot, ifc: lan.IfaceInfo{
				Iface: lan.Iface{Index: 1, Addr: addr, Prefixes: []netip.Prefix{netip.PrefixFrom(addr, 24).Masked()}},
				Name:  "lan0", Up: true, Network: lan.NetworkPrivate}},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(l.Stop)
		return l
	}
	la := start(a, b, "192.168.7.10", 1)
	lb := start(b, a, "192.168.7.20", 2)
	waitFor(t, 45*time.Second, "both found each other on the segment", func() bool {
		return la.Stats().AcksAccepted > 0 && lb.Stats().AcksAccepted > 0
	})

	// the dials the first beacons asked for are over: the device with the higher ID waits 5 s with its own
	time.Sleep(6 * time.Second)

	internet.Drop()
	send("offline")
	waitFor(t, 8*time.Second, "the letter over the LAN", has("offline"))
}
