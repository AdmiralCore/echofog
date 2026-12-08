package convsync

import (
	"context"
	"testing"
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
