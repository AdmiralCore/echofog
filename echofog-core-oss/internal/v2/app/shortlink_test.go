package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

func (f *fakeLinks) Shorten(context.Context, string, *links.Link) {}

func (f *fakeLinks) Expand(_ context.Context, text string) (string, error) {
	f.expanded = append(f.expanded, text)
	return f.full, f.expandErr
}

// A short link is fetched when somebody is added by it, and only then: a preview says whose it is
// without a network.
func TestAShortLinkIsFetchedWhenItIsAddedBy(t *testing.T) {
	r := newRig(t, app.ModePublic)
	short := objects.EncodeShortLink(objects.ShortLink{Account: [32]byte{1}, Anchor: [32]byte{2}, Token: [16]byte{3}, Sum: [8]byte{4}})
	info, err := r.a.Preview("вот: " + short)
	if err != nil || info.Kind != "contact" || len(info.Node) != 64 || len(r.ln.expanded) != 0 {
		t.Fatalf("preview: %+v %v, fetched %d", info, err, len(r.ln.expanded))
	}
	r.ln.expandErr = links.ErrRevoked
	if _, err := r.a.AddByLink(context.Background(), short); !errors.Is(err, links.ErrRevoked) || len(r.ln.redeemed) != 0 {
		t.Fatalf("revoked: %v, redeemed %v", err, r.ln.redeemed)
	}
	r.ln.full, r.ln.expandErr = contactURL, nil
	if _, err := r.a.AddByLink(context.Background(), "вот: "+short); err != nil {
		t.Fatal(err)
	}
	if len(r.ln.redeemed) != 1 || r.ln.redeemed[0] != contactURL || r.ln.expanded[1] != short {
		t.Fatalf("redeemed %v, fetched %v", r.ln.redeemed, r.ln.expanded)
	}
}
