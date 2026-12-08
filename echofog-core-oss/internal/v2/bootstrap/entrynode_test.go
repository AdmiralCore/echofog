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
// drop); a dial of the official list does not. A check marks only a line that is on the user's list:
// the "check" button also takes an official line or one that was never saved.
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
		listed := es[0]
		listed.Listed = true
		bootstrap.New(h, es, func() time.Time { return testNow }).Check(t.Context(), listed)
		if len(h.opts) != 4 { // bootstrap + join of the run, bootstrap of each check
			t.Fatalf("builtin=%v: %d dials, want 4", builtin, len(h.opts))
		}
		wantEntry := []bool{!builtin, !builtin, false, !builtin}
		for i, o := range h.opts {
			if o.EntryNode != wantEntry[i] || o.Explicit == builtin {
				t.Fatalf("builtin=%v dial %d: entry=%v explicit=%v", builtin, i, o.EntryNode, o.Explicit)
			}
		}
	}
}

// A contact link entry is checked through a join: it is marked the same way.
func TestCheckOfACardEntryMarksOnlyAListedLine(t *testing.T) {
	for _, listed := range []bool{false, true} {
		h := &optHost{}
		e := bootstrap.Entry{Kind: bootstrap.KindCard, Card: fakeCard(), Listed: listed}
		bootstrap.New(h, nil, func() time.Time { return testNow }).Check(t.Context(), e)
		if len(h.opts) != 1 || h.opts[0].EntryNode != listed || !h.opts[0].Explicit {
			t.Fatalf("listed=%v: %+v", listed, h.opts)
		}
	}
}

// The manager knows which lines are on the user's own list: not an official one, not a disabled one.
func TestManagerListedIsTheUsersOwnList(t *testing.T) {
	own := "noise3://192.0.2.12:4430?mask=" + hexM
	m, _ := newManager(t, newMemKV(), own, deadLine)
	for line, want := range map[string]bool{own: true, "  " + own: true, listA: false, deadLine: false, "": false} {
		if got := m.Listed(line); got != want {
			t.Errorf("Listed(%.40q) = %v, want %v", line, got, want)
		}
	}
}
