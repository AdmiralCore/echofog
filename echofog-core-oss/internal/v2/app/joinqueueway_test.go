package app_test

// The way in through the queue of an admitter (group-invite.md section 1.4): the creator is away from the
// directory, the maker of the link is off, and the newcomer comes in by the pointer the link carries.

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// admitMail is the anchors of the world: the cards the admitters left there, and who has fetched which.
type admitMail struct {
	mu    sync.Mutex
	kept  map[[16]byte][32]byte          // token -> the account that left a card under it
	knows map[[32]byte]map[[32]byte]bool // reader -> accounts it holds an introduction of
	hold  chan struct{}                  // not nil: no anchor answers until it is closed
}

// admitRuntime is the node of one account as the app needs it for spaces and admission queues.
type admitRuntime struct {
	*spaceFake
	m    *admitMail
	self [32]byte
}

func admitCard(account [32]byte) (token [16]byte, sum [8]byte) {
	t := sha256.Sum256(append([]byte("token"), account[:]...))
	s := sha256.Sum256(append([]byte("card"), account[:]...))
	copy(token[:], t[:])
	copy(sum[:], s[:])
	return token, sum
}

// AdmitPointer opens this node's admission queue of a group and leaves its card on an anchor.
func (r admitRuntime) AdmitPointer(ctx context.Context, _ string) (anchor [32]byte, token [16]byte, sum [8]byte, err error) {
	if hold := r.m.hold; hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return anchor, token, sum, ctx.Err()
		}
	}
	token, sum = admitCard(r.self)
	r.m.mu.Lock()
	r.m.kept[token] = r.self
	r.m.mu.Unlock()
	return nid(200), token, sum, nil
}

// OfferAdmit fetches the card a pointer names, and from then on letters to account have a way.
func (r admitRuntime) OfferAdmit(_ context.Context, account, _ [32]byte, token [16]byte, sum [8]byte) error {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if _, want := admitCard(account); r.m.kept[token] != account || sum != want {
		return errors.New("no card")
	}
	if r.m.knows[r.self] == nil {
		r.m.knows[r.self] = map[[32]byte]bool{}
	}
	r.m.knows[r.self][account] = true
	return nil
}

func TestTheNewcomerComesInThroughTheAdmissionQueueOfAHiddenCreator(t *testing.T) {
	m := &admitMail{kept: map[[16]byte][32]byte{}, knows: map[[32]byte]map[[32]byte]bool{}}
	groupWorldConfig = func(c *app.Config) {
		c.Runtime = admitRuntime{spaceFake: &spaceFake{fakeRuntime: c.Runtime.(*fakeRuntime), self: c.Self}, m: m, self: c.Self}
	}
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	pass := func() {
		for _, n := range ns[:2] {
			n.app.RefreshSpacesForTest(context.Background())
		}
		w.drain()
	}
	pass()
	inv := adminLink(t, w, bob, id, 0)

	off := away(bob)
	w.drop = func(l gLetter) bool {
		// the creator is hidden: no directory names her, only her admission queue reaches her
		if l.from == carol.node && l.to == alice.node {
			m.mu.Lock()
			defer m.mu.Unlock()
			return !m.knows[carol.node][alice.node]
		}
		return off(l)
	}
	if _, err := carol.app.JoinGroup(context.Background(), inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, in := memberRoles(t, alice, id)[carol.nodeHex()]; !in {
		t.Fatalf("the newcomer did not come in through the admission queue: %v", memberRoles(t, alice, id))
	}
}

// An anchor that does not answer holds the admission pointer back, not the rest of the pass: the ways of
// the spaces are published all the same.
func TestASilentAnchorDoesNotHoldTheSpacePass(t *testing.T) {
	m := &admitMail{kept: map[[16]byte][32]byte{}, knows: map[[32]byte]map[[32]byte]bool{}}
	groupWorldConfig = func(c *app.Config) {
		c.Runtime = admitRuntime{spaceFake: &spaceFake{fakeRuntime: c.Runtime.(*fakeRuntime), self: c.Self}, m: m, self: c.Self}
	}
	t.Cleanup(func() { groupWorldConfig = nil })
	_, ns, _ := adminTeam(t, 3)
	m.hold = make(chan struct{})
	defer close(m.hold)

	start := time.Now()
	ns[0].app.RefreshSpacesForTest(context.Background())
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the pass waited %v for the anchor", took)
	}
}
