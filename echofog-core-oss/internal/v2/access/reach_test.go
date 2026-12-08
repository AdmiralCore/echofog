package access_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// listenerless is a rig whose node has no listener: a hidden card builder without addresses and a
// manager without invitation listeners.
type listenerless struct {
	*rig
	nl       *access.Manager
	cardsB   *cards.CardBuilder
	accepted map[[32]byte]bool
	barred   map[[32]byte]bool
}

func newListenerless(t *testing.T) *listenerless {
	t.Helper()
	r := &listenerless{rig: newRig(t), accepted: map[[32]byte]bool{}, barred: map[[32]byte]bool{}}
	b, err := cards.New(cards.Config{Account: r.account.Public(), Device: r.device, HsKey: r.device.Handshake().Public(),
		Role: objects.RoleUser, Devices: r.devices, Release: "0.3.0", Visibility: cards.Hidden, Clock: r.clock})
	if err != nil {
		t.Fatalf("card builder: %v", err)
	}
	r.cardsB = b
	r.openListenerless(t)
	t.Cleanup(func() { r.nl.Close() })
	return r
}

func (r *listenerless) openListenerless(t *testing.T) {
	t.Helper()
	if r.nl != nil {
		r.nl.Close()
	}
	m, err := access.New(access.Config{KV: r.st.Store(access.Namespace + "/nl"), Cards: r.cardsB, Clock: r.clock,
		NoListener: true, Accepted: func(n [32]byte) bool { return r.accepted[n] },
		Barred: func(n [32]byte) bool { return r.barred[n] }})
	if err != nil {
		t.Fatalf("access without a listener: %v", err)
	}
	r.nl = m
}

func contactID(i int) (n [32]byte) { n[0], n[1] = byte(i), byte(i>>8)+1; return n }

func (r *listenerless) standing(t *testing.T) access.Info {
	t.Helper()
	in, err := r.nl.StandingInvite(t.Context())
	if err != nil {
		t.Fatalf("standing invite: %v", err)
	}
	return in
}

func (r *listenerless) redeem(t *testing.T, pid access.PassID, who int) (*access.Redeemed, error) {
	t.Helper()
	return r.nl.Redeem(t.Context(), access.RedeemRequest{PassID: pid, Node: contactID(who), Device: contactID(who + 1000)})
}

func TestReachInvitationHasNoAddress(t *testing.T) {
	r := newListenerless(t)
	if !r.nl.NoListener() {
		t.Fatal("NoListener is not reported")
	}
	in := r.standing(t)
	l, err := objects.ParseLink(in.Link)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	c, err := l.Verify(r.clock.Now())
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if c.Scope != objects.ScopeInvite || len(c.Body.GetAddrs()) != 0 || len(c.Body.GetMaskKeys()) != 0 {
		t.Fatalf("card scope %v, %d addrs, %d masks", c.Scope, len(c.Body.GetAddrs()), len(c.Body.GetMaskKeys()))
	}
	if c.Body.GetFlags()&(objects.FlagUnlisted|objects.FlagInviteScoped) != objects.FlagUnlisted|objects.FlagInviteScoped {
		t.Fatalf("flags %#x", c.Body.GetFlags())
	}
	plan := carrier.Plan(c, carrier.LocalInfo{})
	if len(plan) != 1 || plan[0].Kind != carrier.AttemptRelay {
		t.Fatalf("plan %+v", plan)
	}
	if len(r.nl.MaskKeys()) != 0 || len(r.nl.ContactsKeys()) != 0 {
		t.Fatal("a node without a listener has masking keys")
	}
	// the same link while it is fresh, also after a restart
	r.openListenerless(t)
	if again := r.standing(t); again.Link != in.Link {
		t.Fatal("asking again made another link")
	}
	if _, ok := r.nl.LookupPass(in.ID.Bytes(), r.clock.Now()); !ok {
		t.Fatal("the invitation does not admit after a restart")
	}
}

func TestReachStandingInvitationRenewAndRevoke(t *testing.T) {
	r := newListenerless(t)
	first := r.standing(t)
	if first.MaxEntries != access.StandingEntries || !first.Standing {
		t.Fatalf("standing invitation %+v entries", first.MaxEntries)
	}
	r.clock.Advance(objects.InviteCardLifetime*time.Second - access.StandingRenewBefore + time.Hour)
	next := r.standing(t)
	if next.Link == first.Link {
		t.Fatal("no new invitation with less than 7 days left")
	}
	if _, ok := r.nl.LookupPass(first.ID.Bytes(), r.clock.Now()); !ok {
		t.Fatal("the old invitation must stay valid to its own end")
	}
	if err := r.nl.RevokeStanding(t.Context()); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	for _, id := range []access.PassID{first.ID, next.ID} {
		if _, ok := r.nl.LookupPass(id.Bytes(), r.clock.Now()); ok {
			t.Fatal("a revoked link admits")
		}
	}
	if after := r.standing(t); after.Link == next.Link {
		t.Fatal("the revoked link came back")
	}
}

func TestReachPendingContacts(t *testing.T) {
	if access.MaxNewPendingPerHour != 30 || access.MaxPendingContacts != 100 {
		t.Fatalf("%d new strangers an hour, %d at once", access.MaxNewPendingPerHour, access.MaxPendingContacts)
	}
	r := newListenerless(t)
	// by the standing invitation, as the user's link hands it out
	join := func(who int) (*access.Redeemed, error) { return r.redeem(t, r.standing(t).ID, who) }
	var first *access.Redeemed
	pending := 0
	for ; pending < access.MaxNewPendingPerHour; pending++ {
		red, err := join(pending)
		if err != nil {
			t.Fatalf("redeem %d: %v", pending, err)
		}
		if first == nil {
			first = red
		}
	}
	if _, err := join(1000); !errors.Is(err, access.ErrLimit) {
		t.Fatalf("one more new stranger within the hour: %v", err)
	}
	// a contact the user accepted is not counted
	r.accepted[contactID(1001)] = true
	if red, err := join(1001); err != nil {
		t.Fatalf("an accepted contact: %v", err)
	} else if p, _ := r.nl.Pass(red.PassID); p.Pending {
		t.Fatal("an accepted contact is pending")
	}
	for pending < access.MaxPendingContacts {
		r.clock.Advance(time.Hour + time.Second)
		for n := 0; n < access.MaxNewPendingPerHour && pending < access.MaxPendingContacts; n, pending = n+1, pending+1 {
			if _, err := join(pending + 100); err != nil {
				t.Fatalf("pending stranger %d: %v", pending+1, err)
			}
		}
	}
	r.clock.Advance(time.Hour + time.Second)
	if _, err := join(2000); !errors.Is(err, access.ErrLimit) {
		t.Fatalf("one more than %d pending strangers: %v", access.MaxPendingContacts, err)
	}

	// a pending pass lives 7 days, also when it is renewed
	p, ok := r.nl.Pass(first.PassID)
	if !ok || !p.Pending || p.AccessExpires.After(p.Created.Add(access.PendingTTL)) {
		t.Fatalf("pending pass %+v", p.AccessExpires.Sub(p.Created))
	}
	got, err := r.nl.Renew(t.Context(), first.PassID)
	if err != nil || !got.Pending || got.AccessExpires.After(got.Created.Add(access.PendingTTL)) {
		t.Fatalf("a renewed pending pass: %v %v", got.AccessExpires.Sub(got.Created), err)
	}
	r.accepted[contactID(0)] = true
	if err := r.nl.Promote(); err != nil {
		t.Fatalf("promote: %v", err)
	}
	p, _ = r.nl.Pass(first.PassID)
	if p.Pending || !p.AccessExpires.After(r.clock.Now().Add(access.PendingTTL)) {
		t.Fatalf("an accepted contact: pending %v until %v", p.Pending, p.AccessExpires)
	}
	// invitations come first, pending passes last
	list := r.nl.Reachable()
	if len(list) < 3 || list[0].Kind != access.Invitation || list[1].ID != first.PassID && list[1].Pending {
		t.Fatalf("order of %d passes", len(list))
	}
	seenPending := false
	for _, in := range list {
		if in.Pending {
			seenPending = true
		} else if seenPending {
			t.Fatal("a pending pass is ahead of another one")
		}
	}
}

// One identity that comes in by the standing link again and again spends one entry (review H3).
func TestReachRepeatDoesNotSpendTheStandingLink(t *testing.T) {
	r := newListenerless(t)
	in := r.standing(t)
	for i := 0; i < access.StandingEntries+3; i++ {
		if _, err := r.redeem(t, in.ID, 1); err != nil {
			t.Fatalf("redeem %d of one identity: %v", i, err)
		}
	}
	if p, _ := r.nl.Pass(in.ID); p.Entries != 1 {
		t.Fatalf("one identity spent %d entries", p.Entries)
	}
	if again := r.standing(t); again.Link != in.Link {
		t.Fatal("one identity used up the posted link")
	}
}

// A blocked account gets no pass: not by the link it still holds, not by a session (review H2).
func TestReachBarredAccountGetsNoPass(t *testing.T) {
	r := newListenerless(t)
	in := r.standing(t)
	r.barred[contactID(1)] = true
	if !r.nl.Barred(contactID(1)) || r.nl.Barred(contactID(2)) {
		t.Fatal("Barred does not report the block")
	}
	if _, err := r.redeem(t, in.ID, 1); !errors.Is(err, access.ErrRevoked) {
		t.Fatalf("a blocked account came in by the link: %v", err)
	}
	if _, err := r.nl.Grant(t.Context(), contactID(1), contactID(2), true); !errors.Is(err, access.ErrRevoked) {
		t.Fatalf("a blocked account was granted a pass: %v", err)
	}
	if p, _ := r.nl.Pass(in.ID); p.Entries != 0 {
		t.Fatal("a refused account spent an entry")
	}
}

// A session this node opened with a stored secret accepts nobody: with no pass left, the stranger
// gets a pending one under the same limits, not the pass of a contact (review M1).
func TestReachGrantToAStrangerIsPending(t *testing.T) {
	r := newListenerless(t)
	g, err := r.nl.Grant(t.Context(), contactID(1), contactID(2), false)
	if err != nil || !g.Pending || g.AccessExpires.After(g.Created.Add(access.PendingTTL)) {
		t.Fatalf("a stranger's pass: pending %v, %v, %v", g.Pending, g.AccessExpires.Sub(g.Created), err)
	}
	for i := 1; i < access.MaxNewPendingPerHour; i++ {
		if _, err := r.nl.Grant(t.Context(), contactID(10+i), contactID(2), false); err != nil {
			t.Fatalf("grant %d: %v", i, err)
		}
	}
	if _, err := r.nl.Grant(t.Context(), contactID(100), contactID(2), false); !errors.Is(err, access.ErrLimit) {
		t.Fatalf("pending grants have no limit: %v", err)
	}
	r.accepted[contactID(101)] = true
	if g, err := r.nl.Grant(t.Context(), contactID(101), contactID(2), false); err != nil || g.Pending {
		t.Fatalf("an accepted contact: %v %v", g.Pending, err)
	}
}

func TestReachGrant(t *testing.T) {
	r := newListenerless(t)
	g, err := r.nl.Grant(t.Context(), contactID(1), contactID(2), true)
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if g.Kind != access.Personal || g.Pending || len(g.Secret) != 16 {
		t.Fatalf("grant %+v", g.Kind)
	}
	again, err := r.nl.Grant(t.Context(), contactID(1), contactID(2), false)
	if err != nil || !bytes.Equal(again.Secret, g.Secret) {
		t.Fatalf("a second session makes another pass: %v", err)
	}
	if p, ok := r.nl.LookupPass(g.ID.Bytes(), r.clock.Now()); !ok || !p.Personal {
		t.Fatal("the granted pass does not admit")
	}
	// revoking a contact works without a contacts key
	if _, err := r.nl.RevokeContact(t.Context(), contactID(1)); err != nil {
		t.Fatalf("revoke contact: %v", err)
	}
	if _, ok := r.nl.LookupPass(g.ID.Bytes(), r.clock.Now()); ok {
		t.Fatal("a revoked pass admits")
	}
}

// Who comes in by the link of a space is no stranger of the contact link: the link is posted for
// the whole space, its newcomers are not counted against the strangers, and they take no room from
// them. A removed member's pass from such a link goes; an accepted contact stays.
func TestReachSpaceLinkNewcomersAreNotStrangers(t *testing.T) {
	r := newListenerless(t)
	space, err := r.nl.Mint(t.Context(), access.MintOptions{MaxEntries: 500, LinkTTL: 24 * time.Hour, Space: true})
	if err != nil {
		t.Fatalf("the invitation of a space link: %v", err)
	}
	var passes []access.PassID
	for i := 0; i < access.MaxPendingContacts+5; i++ {
		red, err := r.redeem(t, space.PassID, i)
		if err != nil {
			t.Fatalf("newcomer %d of a space link: %v", i+1, err)
		}
		passes = append(passes, red.PassID)
	}
	// it stays a stranger as far as addresses and registration go
	if p, ok := r.nl.Pass(passes[0]); !ok || !p.Pending {
		t.Fatalf("a newcomer the user has not accepted: %v %+v", ok, p.Pending)
	}
	// the flag is kept: after a restart the strangers have all their room
	r.openListenerless(t)
	standing := r.standing(t)
	for i := 0; i < access.MaxNewPendingPerHour; i++ {
		if _, err := r.redeem(t, standing.ID, 1000+i); err != nil {
			t.Fatalf("stranger %d of the contact link: %v", i+1, err)
		}
	}
	if _, err := r.redeem(t, standing.ID, 1999); !errors.Is(err, access.ErrLimit) {
		t.Fatalf("the strangers of the contact link are not counted: %v", err)
	}

	if n, err := r.nl.RevokeNewcomer(contactID(0)); err != nil || n != 1 {
		t.Fatalf("the pass of a removed newcomer: %d %v", n, err)
	}
	if _, ok := r.nl.LookupPass(passes[0].Bytes(), r.clock.Now()); ok {
		t.Fatal("the pass of a removed newcomer still admits")
	}
	r.accepted[contactID(1)] = true
	if err := r.nl.Promote(); err != nil {
		t.Fatal(err)
	}
	if n, err := r.nl.RevokeNewcomer(contactID(1)); err != nil || n != 0 {
		t.Fatalf("a contact lost its pass with a space: %d %v", n, err)
	}
	if n, err := r.nl.RevokeNewcomer(contactID(1000)); err != nil || n != 0 {
		t.Fatalf("a stranger of the contact link is no newcomer of a space: %d %v", n, err)
	}
}

// The contact link is posted for many people: how many came by it over its life spends nothing. Only
// who is held at once is bounded (circuits at the node, strangers not yet accepted).
func TestReachStandingLinkTakesSeventyInARow(t *testing.T) {
	r := newListenerless(t)
	in := r.standing(t)
	for i := 0; i < 70; i++ {
		if i > 0 && i%access.MaxNewPendingPerHour == 0 {
			r.clock.Advance(time.Hour + time.Second)
		}
		if _, err := r.redeem(t, in.ID, i); err != nil {
			t.Fatalf("person %d of 70 by the posted link: %v", i+1, err)
		}
	}
	if _, ok := r.nl.LookupPass(in.ID.Bytes(), r.clock.Now()); !ok {
		t.Fatal("the posted link no longer admits")
	}
	if again := r.standing(t); again.Link != in.Link {
		t.Fatal("the posted link gave way to another one: those who hold it are left out")
	}
}

// The other way round: the strangers of the contact link have taken all their room, and the link of
// a space still lets in.
func TestReachSpaceLinkOpensWhenTheStrangerQuotaIsTaken(t *testing.T) {
	r := newListenerless(t)
	standing := r.standing(t)
	for i := 0; i < access.MaxNewPendingPerHour; i++ {
		if _, err := r.redeem(t, standing.ID, i); err != nil {
			t.Fatalf("stranger %d of the contact link: %v", i+1, err)
		}
	}
	if _, err := r.redeem(t, standing.ID, 999); !errors.Is(err, access.ErrLimit) {
		t.Fatalf("the room of the strangers is not taken: %v", err)
	}
	space, err := r.nl.Mint(t.Context(), access.MintOptions{MaxEntries: 500, LinkTTL: 24 * time.Hour, Space: true})
	if err != nil {
		t.Fatalf("the invitation of a space link: %v", err)
	}
	if _, err := r.redeem(t, space.PassID, 1000); err != nil {
		t.Fatalf("a newcomer of a space link while the room of the strangers is taken: %v", err)
	}
}
