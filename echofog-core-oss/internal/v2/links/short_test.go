package links_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// shelf is an anchor that keeps the cards of short links.
type shelf struct {
	blobs map[[16]byte][]byte
	down  bool
}

func (s *shelf) PutLinkCard(_ context.Context, name string, blob []byte) (anchor [32]byte, token [16]byte, err error) {
	if s.down {
		return anchor, token, errors.New("no anchor")
	}
	sum := sha256.Sum256([]byte(name))
	copy(token[:], sum[:])
	if s.blobs == nil {
		s.blobs = map[[16]byte][]byte{}
	}
	s.blobs[token] = append([]byte(nil), blob...)
	return [32]byte{9}, token, nil
}

func (s *shelf) GetLinkCard(_ context.Context, anchor [32]byte, token [16]byte, _ [8]byte) ([]byte, error) {
	if s.down || anchor != [32]byte{9} {
		return nil, errors.New("no answer")
	}
	b, ok := s.blobs[token]
	if !ok {
		return nil, links.ErrNoLinkCard
	}
	return b, nil
}

func withShelf(t *testing.T, r *rig, s *shelf) *links.Service {
	t.Helper()
	svc, err := links.New(links.Config{Cards: r.builder, Clock: &fakeClock{now: testNow}, LinkCards: s})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestAContactLinkIsShortAndExpandsToTheFullOne(t *testing.T) {
	r := newRig(t, cards.Visible)
	s := &shelf{}
	svc := withShelf(t, r, s)
	l := mustContact(t, svc)
	if len(l.URL) > 400 || l.Full == "" || strings.Contains(l.URL, "card=") {
		t.Fatalf("url of %d characters, full %q", len(l.URL), l.Full)
	}
	if _, err := links.Open(l.Full, testNow); err != nil {
		t.Fatalf("the full link: %v", err)
	}
	long, err := svc.Expand(context.Background(), l.URL)
	if err != nil || long != l.Full {
		t.Fatalf("expand: %v", err)
	}
	if got, err := svc.Expand(context.Background(), l.Full); err != nil || got != l.Full {
		t.Fatalf("a long link is left as it is: %v", err)
	}
	// without a network the link still says whose it is
	p, ok := links.PreviewShort(l.URL)
	node, _ := r.ids()
	if !ok || p.Node != node || p.Kind != links.KindContact {
		t.Fatalf("offline: %v %+v", ok, p)
	}
}

func TestACardThatIsNotTheOneOfTheLinkIsRefused(t *testing.T) {
	r := newRig(t, cards.Visible)
	s := &shelf{}
	svc := withShelf(t, r, s)
	l := mustContact(t, svc)
	short, err := objects.ParseShortLink(l.URL)
	if err != nil {
		t.Fatal(err)
	}
	good := s.blobs[short.Token]
	s.blobs[short.Token] = append(append([]byte(nil), good...), '&', 'x')
	if _, err := svc.Expand(context.Background(), l.URL); !errors.Is(err, links.ErrMismatch) {
		t.Fatalf("a changed card: %v", err)
	}
	// the sum of the link fits, the account does not
	s.blobs[short.Token] = good
	other := *short
	other.Account[0] ^= 1
	if _, err := svc.Expand(context.Background(), objects.EncodeShortLink(other)); !errors.Is(err, links.ErrMismatch) {
		t.Fatalf("another account: %v", err)
	}
}

func TestAShortLinkSaysWhyItDoesNotOpen(t *testing.T) {
	r := newRig(t, cards.Visible)
	s := &shelf{}
	svc := withShelf(t, r, s)
	l := mustContact(t, svc)
	s.blobs = nil
	if _, err := svc.Expand(context.Background(), l.URL); !errors.Is(err, links.ErrRevoked) {
		t.Fatalf("revoked: %v", err)
	}
	s.down = true
	if _, err := svc.Expand(context.Background(), l.URL); !errors.Is(err, links.ErrNoCardReach) {
		t.Fatalf("no anchor: %v", err)
	}
	// and with no anchor to put the card on, the link is the long one
	if long := mustContact(t, svc); long.Full != "" || !strings.Contains(long.URL, "card=") {
		t.Fatalf("fallback: %+v", long)
	}
}
