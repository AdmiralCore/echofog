package node_test

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// The entry node of someone's link is an address they named: with a relay-only route it is not dialed until the user
// agreed to it.
func TestARelayOnlyRouteDialsTheEntryOfALinkOnlyWithConsent(t *testing.T) {
	var dials atomic.Int32
	guest := reachClientWith(t, func(cfg *node.Config) {
		cfg.DialContext = func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			return nil, errors.New("the test lets nothing out")
		}
	})
	guest.rt.SetCallRoute(route.Relay)
	their := newTestNodeFull(t, cards.Hidden, true, nil, nil, nil, nil)
	their.start(t)
	card := their.peerCard(t)
	var at *pb.Addr
	for _, a := range card.Addrs() {
		if a.GetSuite() == objects.SuiteReality2QUIC {
			at = proto.Clone(a).(*pb.Addr)
			at.Suite = objects.SuiteReality2TCP
		}
	}
	if at == nil {
		t.Fatal("no camouflaged address: the test proves nothing")
	}
	entry := bootstrap.Entry{Kind: bootstrap.KindDevice, Device: [32]byte(their.id.DeviceID), Addr: at,
		Mask: keys.AKey(card.Body.GetMaskKeys()[0].GetKey()), Line: "from a link", FromLink: true}
	run := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		bootstrap.New(guest.rt, []bootstrap.Entry{entry}, time.Now).Run(ctx)
	}
	run()
	if n := dials.Load(); n != 0 {
		t.Fatalf("%d direct dials before consent", n)
	}
	entry.Consented = true
	run()
	if n := dials.Load(); n != 1 {
		t.Fatalf("%d direct dials after consent, want 1", n)
	}
}
