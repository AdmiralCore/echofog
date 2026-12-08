package links_test

import (
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/access"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

type fakeIntros struct {
	raw     []byte
	asked   []string
	public  bool
	closed  []string
	offered [][32]byte
}

func (f *fakeIntros) LinkIntro(name string, _ time.Time, public bool) ([]byte, error) {
	f.asked, f.public = append(f.asked, name), public
	if f.raw == nil {
		return nil, errors.New("not ready")
	}
	return f.raw, nil
}
func (f *fakeIntros) CloseLinkQueue(name string) error { f.closed = append(f.closed, name); return nil }
func (f *fakeIntros) OfferLink(account [32]byte, _ *chatpb.LinkIntro) error {
	f.offered = append(f.offered, account)
	return nil
}

func TestTheContactLinkCarriesTheIntroAndIsTakenOnOpening(t *testing.T) {
	r := newRig(t, cards.Visible)
	f := &fakeIntros{}
	s := introService(t, r, f)
	bare := mustContact(t, s)
	if pv, err := s.Open(bare.URL); err != nil || pv.Intro != nil {
		t.Fatalf("with no card to give: %v", err)
	}
	if err := s.Introduce(bare.URL); !errors.Is(err, links.ErrNoIntro) {
		t.Fatalf("a bare link introduced: %v", err)
	}
	raw, err := proto.Marshal(introFor(t, r.account, r.device))
	if err != nil {
		t.Fatal(err)
	}
	f.raw = raw
	full := mustContact(t, s)
	pv, err := s.Open(full.URL)
	if err != nil || pv.Intro == nil {
		t.Fatalf("the link has no intro: %v", err)
	}
	if !f.public || f.asked[len(f.asked)-1] != links.ContactQueue {
		t.Fatalf("asked %v public %v", f.asked, f.public)
	}
	if err := s.Introduce(full.URL); err != nil || len(f.offered) != 1 || f.offered[0] != pv.Node {
		t.Fatalf("offered %d: %v", len(f.offered), err)
	}
	var id access.PassID
	if err := s.Revoke(id); err != nil || len(f.closed) != 1 || f.closed[0] != links.PassQueue(id) {
		t.Fatalf("closed %v: %v", f.closed, err)
	}
}

func introService(t *testing.T, r *rig, f *fakeIntros) *links.Service {
	t.Helper()
	cfg := links.Config{Cards: r.builder, Clock: &fakeClock{now: testNow}, Intros: f}
	if r.mgr != nil {
		cfg.Inviter = r.mgr
	}
	s, err := links.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAPersonalInvitationCarriesTheIntroOverAQueueOfItsPass(t *testing.T) {
	r := newRig(t, cards.Hidden)
	raw, err := proto.Marshal(introFor(t, r.account, r.device))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIntros{raw: raw}
	s := introService(t, r, f)
	inv, err := s.Invite(t.Context(), access.MintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pv, err := s.Open(inv.URL)
	if err != nil || pv.Intro == nil || pv.Kind != links.KindInvitation {
		t.Fatalf("the invitation: %v", err)
	}
	if f.public || len(f.asked) != 1 || f.asked[0] != links.PassQueue(inv.PassID) {
		t.Fatalf("asked %v public %v", f.asked, f.public)
	}
	many, err := s.Invite(t.Context(), access.MintOptions{MaxEntries: 5})
	if err != nil {
		t.Fatal(err)
	}
	if pv, err := s.Open(many.URL); err != nil || pv.Intro != nil {
		t.Fatalf("a link for several people carries an intro: %v", err)
	}
}
