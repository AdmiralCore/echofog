package bootstrap_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// optHost records how each dial of a run was asked for.
type optHost struct {
	fakeHost
	opts []node.DialOpt
}

func (h *optHost) Session(ctx context.Context, peer node.DeviceID, opt node.DialOpt) (node.Peer, *mux.Session, error) {
	h.opts = append(h.opts, opt)
	return h.fakeHost.Session(ctx, peer, opt)
}

func (h *optHost) DialBootstrap(ctx context.Context, t node.BootstrapTarget, opt node.DialOpt) (*node.BootstrapResult, error) {
	h.opts = append(h.opts, opt)
	return h.fakeHost.DialBootstrap(ctx, t, opt)
}

// Every dial of a user's own entry says so (the runtime backs such a pair off only briefly after a
// drop); a dial of the official list does not.
func TestUserEntryDialsAreMarkedAsEntryNode(t *testing.T) {
	for _, builtin := range []bool{false, true} {
		es, err := bootstrap.Parse(listB, testNow)
		if err != nil {
			t.Fatal(err)
		}
		es[0].Builtin = builtin
		h := &optHost{fakeHost: fakeHost{result: &node.BootstrapResult{Card: fakeCard(), Verified: true}}}
		h.result.Card.DeviceID = es[0].Device
		bootstrap.New(h, es, func() time.Time { return testNow }).Run(t.Context())
		bootstrap.New(h, es, func() time.Time { return testNow }).Check(t.Context(), es[0])
		if len(h.opts) != 3 { // bootstrap + join of the run, bootstrap of the check
			t.Fatalf("builtin=%v: %d dials, want 3", builtin, len(h.opts))
		}
		for i, o := range h.opts {
			if o.EntryNode == builtin || o.Explicit == builtin {
				t.Fatalf("builtin=%v dial %d: entry=%v explicit=%v", builtin, i, o.EntryNode, o.Explicit)
			}
		}
	}
}
