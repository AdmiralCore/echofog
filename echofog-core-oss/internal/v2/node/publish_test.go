package node_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// settableClock is a raw clock a test moves forward.
type settableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *settableClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *settableClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newPublishNode(t *testing.T, raw *settableClock) *testNode {
	t.Helper()
	clk, err := clock.New(clock.Config{Now: raw.Now})
	if err != nil {
		t.Fatalf("clock.New: %v", err)
	}
	nd := newTestNodeWith(t, cards.Visible, true, nil, nil, func(c *node.Config) { c.Clock = clk })
	nd.start(t)
	return nd
}

// ownDevices returns the devices/2 record among the node's own DHT records, verified at now.
func ownDevices(t *testing.T, nd *testNode, now time.Time) (*objects.DeviceList, []byte) {
	t.Helper()
	var found *objects.DeviceList
	var raw []byte
	for _, rec := range node.OwnDHTRecords(nd.rt) {
		dl, err := objects.VerifyDeviceList(rec, now)
		if errors.Is(err, objects.ErrWrongLabel) || errors.Is(err, objects.ErrExpired) {
			continue // the card expires after 7 days of the moved clock; an expired list is not skipped silently: it is missing
		}
		if err != nil {
			t.Fatalf("own device list: %v", err)
		}
		if found != nil {
			t.Fatal("two device lists among the own records")
		}
		found, raw = dl, rec
	}
	return found, raw
}

// The node publishes its account's device list under the node ID next to the public card
// (objects.md §6, dht.md §2): this is the first step of the chain node ID → devices → card.
func TestOwnRecordsContainDeviceListAndPublicCard(t *testing.T) {
	t.Parallel()
	raw := &settableClock{now: time.Now()}
	nd := newPublishNode(t, raw)

	dl, _ := ownDevices(t, nd, raw.Now())
	if dl == nil {
		t.Fatal("no devices/2 among the own DHT records")
	}
	if dl.NodeID != [32]byte(nd.id.NodeID) {
		t.Fatalf("device list is signed for node %x, want %x", dl.NodeID[:4], nd.id.NodeID[:4])
	}
	if !dl.Contains(nd.device.Public()) {
		t.Fatal("the list does not name this device")
	}
	var cardSeen bool
	for _, rec := range node.OwnDHTRecords(nd.rt) {
		if c, err := objects.VerifyCard(rec, raw.Now()); err == nil {
			cardSeen = true
			if !c.Publishable() {
				t.Fatalf("own record is a non-publishable card (scope %v)", c.Scope)
			}
		}
	}
	if !cardSeen {
		t.Fatal("no public card among the own records")
	}
}

// A list is issued again when less than 10 days remain (objects.md §6) with a higher seq, and
// the issued list is kept in the store (AD13).
func TestDeviceListIsReissuedWhenTenDaysRemain(t *testing.T) {
	t.Parallel()
	raw := &settableClock{now: time.Now()}
	nd := newPublishNode(t, raw)

	first, firstRaw := ownDevices(t, nd, raw.Now())
	if first == nil {
		t.Fatal("no devices/2")
	}
	if left := time.Unix(int64(first.Env.NotAfter), 0).Sub(raw.Now()); left > 30*24*time.Hour {
		t.Fatalf("lifetime %v exceeds 30 days", left)
	}

	raw.add(19 * 24 * time.Hour) // 11 days remain: no new list
	same, sameRaw := ownDevices(t, nd, raw.Now())
	if same == nil || !bytes.Equal(sameRaw, firstRaw) {
		t.Fatal("the list was issued again with 11 days remaining")
	}

	raw.add(2 * 24 * time.Hour) // 9 days remain
	next, _ := ownDevices(t, nd, raw.Now())
	if next == nil {
		t.Fatal("no devices/2 after 21 days")
	}
	if next.Env.Seq <= first.Env.Seq {
		t.Fatalf("seq %d after %d: the reader memory would refuse it", next.Env.Seq, first.Env.Seq)
	}
	if next.Env.NotAfter <= first.Env.NotAfter {
		t.Fatal("the new list does not live longer")
	}
	if left := time.Unix(int64(next.Env.NotAfter), 0).Sub(raw.Now()); left < 25*24*time.Hour {
		t.Fatalf("new list has only %v left", left)
	}

	kept, err := nd.store.Store(node.PublishNamespace).Get([]byte("devices"))
	if err != nil || len(kept) == 0 {
		t.Fatalf("the issued list is not kept in the store: %v", err)
	}
}

// A seq that restarts from a lost store must not be below what readers saw: it follows the clock.
func TestDeviceListSeqFollowsTheClock(t *testing.T) {
	t.Parallel()
	raw := &settableClock{now: time.Now()}
	nd := newPublishNode(t, raw)
	dl, _ := ownDevices(t, nd, raw.Now())
	if dl == nil {
		t.Fatal("no devices/2")
	}
	if dl.Env.Seq < uint64(raw.Now().Unix()) {
		t.Fatalf("seq %d is below the clock %d", dl.Env.Seq, raw.Now().Unix())
	}
}

func sealOwnHint(t *testing.T, nd *testNode, seq uint64, notAfter time.Time) []byte {
	t.Helper()
	body, err := objects.Marshal(&pb.MailboxHint{})
	if err != nil {
		t.Fatal(err)
	}
	var rec []byte
	err = nd.device.WithSigner(func(s *keys.Signer) error {
		var err error
		rec, err = objects.Seal(objects.LabelMailboxHint, s, seq, uint64(notAfter.Unix()), body)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// Prekeys and mailbox hints go through the same helper (T7.1, T7.4): an own record is accepted.
func TestPublishOwnAcceptsOwnRecords(t *testing.T) {
	t.Parallel()
	raw := &settableClock{now: time.Now()}
	nd := newPublishNode(t, raw)

	if err := nd.rt.PublishOwn(sealOwnHint(t, nd, 1, raw.Now().Add(time.Hour))); err != nil {
		t.Fatalf("own mailbox hint: %v", err)
	}
	pub, ok := nd.rt.Cards().Own(objects.ScopePublic)
	if !ok {
		t.Fatal("no public card")
	}
	if err := nd.rt.PublishOwn(pub); err != nil {
		t.Fatalf("own public card: %v", err)
	}
	_, devRaw := ownDevices(t, nd, raw.Now())
	if err := nd.rt.PublishOwn(devRaw); err != nil {
		t.Fatalf("own device list: %v", err)
	}
}

// The helper never lets a record out that is not this node's own, nor a card that is not public
// (objects.md §3.3): a peer card carries the noise3 masking keys.
func TestPublishOwnRefusesForeignAndNonPublic(t *testing.T) {
	t.Parallel()
	raw := &settableClock{now: time.Now()}
	nd := newPublishNode(t, raw)
	other := newPublishNode(t, raw)

	peer, ok := nd.rt.Cards().Own(objects.ScopePeer)
	if !ok {
		t.Fatal("no peer card")
	}
	if err := nd.rt.PublishOwn(peer); !errors.Is(err, dht.ErrNotPublishable) {
		t.Fatalf("own peer card: %v, want ErrNotPublishable", err)
	}
	// The same rule holds one level down, for whoever calls the DHT client directly.
	if err := nd.rt.DHT().Publish(peer); !errors.Is(err, dht.ErrNotPublishable) {
		t.Fatalf("DHT().Publish of a peer card: %v, want ErrNotPublishable", err)
	}
	if _, err := nd.rt.DHT().Put(context.Background(), peer); !errors.Is(err, dht.ErrNotPublishable) {
		t.Fatalf("DHT().Put of a peer card: %v, want ErrNotPublishable", err)
	}

	foreign := sealOwnHint(t, other, 1, raw.Now().Add(time.Hour))
	if err := nd.rt.PublishOwn(foreign); err == nil {
		t.Fatal("a record signed by another device was accepted")
	}
	otherPub, _ := other.rt.Cards().Own(objects.ScopePublic)
	if err := nd.rt.PublishOwn(otherPub); err == nil {
		t.Fatal("another node's card was accepted")
	}
	_, otherDev := ownDevices(t, other, raw.Now())
	if err := nd.rt.PublishOwn(otherDev); err == nil {
		t.Fatal("another account's device list was accepted")
	}
	if err := nd.rt.PublishOwn([]byte("garbage")); err == nil {
		t.Fatal("garbage was accepted")
	}
}

// dht.md §7: records of hidden or unlisted nodes are never published. Every profile that has no
// public listing offers nothing to the DHT, registers nothing, and the helper refuses all labels,
// the device list included (it would tie the node ID to the device key).
func TestUnlistedProfilesPublishNothing(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		vis    cards.Visibility
		cover  bool
		listed bool
	}{
		{"visible with cover", cards.Visible, true, true},
		{"visible without cover (D37)", cards.Visible, false, false},
		{"hidden", cards.Hidden, false, false},
		{"hidden with cover", cards.Hidden, true, false},
		{"anonymous", cards.Anonymous, false, false},
		{"anonymous with cover", cards.Anonymous, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := &settableClock{now: time.Now()}
			clk, err := clock.New(clock.Config{Now: raw.Now})
			if err != nil {
				t.Fatal(err)
			}
			nd := newTestNodeWith(t, tc.vis, tc.cover, nil, nil, func(c *node.Config) { c.Clock = clk })
			nd.start(t)

			own := node.OwnDHTRecords(nd.rt)
			if tc.listed && len(own) != 2 {
				t.Fatalf("a listed node offers %d records, want the list and the card", len(own))
			}
			if !tc.listed && len(own) != 0 {
				t.Fatalf("an unlisted node offers %d records to the DHT", len(own))
			}

			accepted, err := node.AccountListForTest(nd.rt)
			if err != nil || accepted == nil {
				t.Fatal("no list", err)
			}
			hint := sealOwnHint(t, nd, 1, raw.Now().Add(time.Hour))
			for name, rec := range map[string][]byte{"devices": accepted.Env.Raw, "mailbox-hint": hint} {
				err := nd.rt.PublishOwn(rec)
				if tc.listed && err != nil {
					t.Fatalf("%s of a listed node: %v", name, err)
				}
				if !tc.listed && err == nil {
					t.Fatalf("%s of an unlisted node was accepted", name)
				}
			}

			nd.rt.DHT().Step(context.Background())
			want := 0
			if tc.listed {
				want = 3 // the list and the card of the node itself, and the hint
			}
			if got := nd.rt.DHT().Pending(); got != want {
				t.Fatalf("%d records registered for republication, want %d", got, want)
			}
		})
	}
}

// The seq of a new list is above the previous one even when the clock is behind it.
func TestDeviceListSeqIsAbovePreviousWhenClockIsBehind(t *testing.T) {
	t.Parallel()
	raw := &settableClock{now: time.Now()}
	clk, err := clock.New(clock.Config{Now: raw.Now})
	if err != nil {
		t.Fatal(err)
	}
	nd := newTestNodeWith(t, cards.Visible, true, nil, nil, func(c *node.Config) { c.Clock = clk })
	ahead := uint64(raw.Now().Unix()) + 1_000_000
	old, err := nd.account.SealDeviceList(ahead, uint64(raw.Now().Add(5*24*time.Hour).Unix()),
		[]identity.DeviceEntry{{Key: nd.device.Public(), Added: raw.Now(), Primary: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := nd.store.Store(node.PublishNamespace).Put([]byte("devices"), old); err != nil {
		t.Fatal(err)
	}
	nd.start(t)

	dl, _ := ownDevices(t, nd, raw.Now())
	if dl == nil {
		t.Fatal("no devices/2")
	}
	if dl.Env.Seq != ahead+1 {
		t.Fatalf("seq %d, want %d: a list at or below the previous one is refused by the readers", dl.Env.Seq, ahead+1)
	}
}
