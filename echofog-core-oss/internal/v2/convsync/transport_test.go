package convsync

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

var _ SpaceTransport = p2p{}

// Asking the members for what is new is a comparison; there is no cursor to keep.
func TestFetchingFromTheMembersIsAComparison(t *testing.T) {
	w := newMailWorld(t, 3)
	w.deliver()
	tape := taped(w, 0, false, 1, 2)
	e := w.ms[0].eng
	next, err := p2p{e}.FetchSince(context.Background(), w.group, nil)
	if err != nil || next != nil {
		t.Fatalf("%x, %v", next, err)
	}
	if went, _ := tape.take(); len(went) == 0 {
		t.Error("nobody was asked")
	}
}

type testTransport struct {
	took [][]byte
	err  error
}

func (tt *testTransport) Publish(_ context.Context, _ convlog.Conv, raw []byte) error {
	tt.took = append(tt.took, raw)
	return tt.err
}
func (tt *testTransport) FetchSince(context.Context, convlog.Conv, []byte) ([]byte, error) {
	return nil, nil
}
func (tt *testTransport) Subscribe(context.Context, convlog.Conv, func()) func() { return func() {} }

// A configured transport takes the event beside the members; one that fails changes nothing for them.
func TestAConfiguredTransportTakesTheEventBesideTheMembers(t *testing.T) {
	w := newMailWorld(t, 3)
	w.deliver()
	tape := taped(w, 0, false, 1, 2)
	e := w.ms[0].eng
	down, up := &testTransport{err: errors.New("closed")}, &testTransport{}
	e.cfg.Transports = func(convlog.Conv) []SpaceTransport { return []SpaceTransport{down, up} }
	raw := said(t, e, w.group, "both ways")
	if err := e.Publish(context.Background(), w.group, raw); err != nil {
		t.Fatal(err)
	}
	if len(down.took) != 1 || len(up.took) != 1 || !bytes.Equal(up.took[0], raw) {
		t.Fatalf("took %d, %d", len(down.took), len(up.took))
	}
	if went, _ := tape.take(); len(went) == 0 {
		t.Error("the members got nothing")
	}
}
