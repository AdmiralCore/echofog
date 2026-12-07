package node_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

// oneSpace is what a member knows of a space: everybody is in it, and one secret leads to the owner.
type oneSpace struct {
	device [32]byte
	secret []byte
}

func (oneSpace) Member(string, [32]byte) bool { return true }
func (s oneSpace) Way(device [32]byte) ([]byte, bool) {
	if device != s.device {
		return nil, false
	}
	return s.secret, true
}

// spaceOwner gives the owner a group pass and tells the caller that way, as a reach record would.
func spaceOwner(t *testing.T, owner, caller *reachClient) (*objects.Card, []byte) {
	t.Helper()
	in, err := owner.mgr.GroupPass(context.Background(), "space")
	if err != nil {
		t.Fatalf("a group pass: %v", err)
	}
	card, err := objects.VerifyCard(in.Card, time.Now())
	if err != nil {
		t.Fatalf("the card of the pass: %v", err)
	}
	owner.rt.SetSpaceWays(oneSpace{})
	caller.rt.SetSpaceWays(oneSpace{device: [32]byte(owner.id.DeviceID), secret: in.Secret})
	owner.rt.KickReachRegisterForTest()
	return card, in.Secret
}

// Every member of a space holds the secrets of the others: any of them could register another's ID.
// A dial by such a secret names the node it means, so it reaches its owner past another registrant
// (drafts/reach-card.md §6, W3; review B3).
func TestReachSpaceSecretNamesTheNodeItMeans(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, nil)
	squatter, owner, caller := newReachClient(t), newReachClient(t), newReachClient(t)
	for _, c := range []*reachClient{squatter, owner, caller} {
		c.join(t, r)
	}
	card, secret := spaceOwner(t, owner, caller)
	waitFor(t, 20*time.Second, "the group pass is registered", func() bool {
		return r.rt.RelayRegistrationsForTest(owner.id.NodeID) > 0
	})
	registerAs(t, squatter, r, punch.RendezvousID(secret, punch.Day(time.Now())))

	if err := dialPass(caller, owner, card, nil, false); err != nil {
		t.Fatalf("the way of a space does not reach its owner past another registrant: %v", err)
	}
}

// Through a relay that would ignore the name, a secret of a space is not dialed at all.
func TestReachSpaceSecretNeedsABoundRelay(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, node.OldRelayForTest)
	owner, caller := newReachClient(t), newReachClient(t)
	owner.join(t, r)
	caller.join(t, r)
	card, secret := spaceOwner(t, owner, caller)
	// even if the ID is at the relay, the dialer does not use it there
	registerAs(t, owner, r, punch.RendezvousID(secret, punch.Day(time.Now())))

	if err := dialPass(caller, owner, card, nil, false); err == nil {
		t.Fatal("a secret of a space was dialed through an old relay")
	}
}

// The invitation a space link carries is marked as one: those who come by it are not held to the
// limits of strangers (review B1).
func TestReachTheWayOfASpaceLinkTakesManyNewcomers(t *testing.T) {
	t.Parallel()
	r := newReachRelay(t, nil)
	owner := newReachClientWith(t, func([32]byte) bool { return false }) // nobody is a contact
	owner.join(t, r)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, secret, err := owner.rt.LinkWay(ctx, 200, time.Hour)
	if err != nil {
		t.Fatalf("the way of a link: %v", err)
	}
	var pass access.PassID
	passes, err := owner.mgr.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range passes {
		if string(in.Secret) == string(secret) {
			pass = in.ID
		}
	}
	for i := 0; i < access.MaxNewPendingPerHour+5; i++ {
		who := [32]byte{byte(i + 1), 7}
		if _, err := owner.mgr.Redeem(ctx, access.RedeemRequest{PassID: pass, Node: who, Device: [32]byte{byte(i + 1), 8}}); err != nil {
			t.Fatalf("newcomer %d: %v", i+1, err)
		}
	}
}
