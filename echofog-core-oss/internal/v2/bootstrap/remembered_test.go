package bootstrap_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// relayOnlyHost is a host with a relay-only route: an address somebody else named is not dialed.
type relayOnlyHost struct{ fakeHost }

func (*relayOnlyHost) NamedAddressBarred() bool { return true }

// A remembered node comes from a trusted source: with a relay-only route it is dialed as a node of the
// signed list is, while a node from a link waits for consent. Neither of them is the user's own line.
func TestARememberedNodeIsDialedWithARelayOnlyRoute(t *testing.T) {
	es, err := bootstrap.Parse(listB, testNow)
	if err != nil {
		t.Fatal(err)
	}
	remembered, linked := es[0], es[0]
	remembered.Remembered, linked.FromLink = true, true

	h := &relayOnlyHost{fakeHost{result: &node.BootstrapResult{Card: fakeCard()}}}
	bootstrap.New(h, []bootstrap.Entry{linked}, func() time.Time { return testNow }).Run(context.Background())
	if len(h.opts) != 0 {
		t.Fatalf("a node from a link without consent was dialed %d times", len(h.opts))
	}
	bootstrap.New(h, []bootstrap.Entry{remembered}, func() time.Time { return testNow }).Run(context.Background())
	if len(h.opts) == 0 {
		t.Fatal("the remembered node was not dialed")
	}
	if o := h.opts[0]; !o.ListEntry || o.Explicit || o.EntryNode {
		t.Fatalf("dialed as %+v", o)
	}
}
