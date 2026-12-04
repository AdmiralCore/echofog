package app

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/access"
)

type revokeRT struct{ Runtime }

func (revokeRT) RevokeAccess(context.Context, access.PassID) (*access.RevokeResult, error) {
	return &access.RevokeResult{}, nil
}

type revokeLinks struct {
	Links
	got []access.PassID
}

func (l *revokeLinks) Revoke(id access.PassID) error { l.got = append(l.got, id); return nil }

// A revoked invitation ends the queue of its link.
func TestRevokingAPassEndsTheQueueOfItsLink(t *testing.T) {
	l := &revokeLinks{}
	a := &App{cfg: Config{Runtime: revokeRT{}, Links: l}}
	id := access.PassID{1, 2, 3}
	if _, err := a.RevokePass(context.Background(), id.String()); err != nil {
		t.Fatal(err)
	}
	if len(l.got) != 1 || l.got[0] != id {
		t.Fatalf("%v", l.got)
	}
}
