package node_test

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// two devices of the account of one phrase (MULTIDEVICE-1): the second does not wipe the first from the list, takes no
// writing role while the first is the main one, and can be made the main one by the person.
func TestTwoDevicesOfOnePhraseShareTheListAndOnlyOneWrites(t *testing.T) {
	oldIdentity, oldSeq := newIdentity, listSeq
	defer func() { newIdentity, listSeq = oldIdentity, oldSeq }()
	seeds, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	second, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	second.Account = seeds.Account // the same phrase, another device
	device := func(s identity.ThrowawaySeeds) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = 1
		return newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {})
	}
	a, b := device(seeds), device(second)
	if a.id.NodeID != b.id.NodeID || a.id.DeviceID == b.id.DeviceID {
		t.Fatal("the test needs two devices of one account")
	}
	list := func(n *testNode) *objects.DeviceList {
		t.Helper()
		raw, err := node.CurrentDeviceListForTest(n.rt)
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyDeviceList(raw, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	hand := func(from, to *testNode) {
		t.Helper()
		if err := to.rt.AddOwnDeviceListForTest(list(from).Env.Raw); err != nil {
			t.Fatal(err)
		}
	}

	if r := a.rt.DeviceRole(); !r.Writer || !r.Primary || r.Devices != 1 {
		t.Fatalf("a lone device: %+v", r)
	}
	first := list(a)

	// the second device meets the list of the first, and adds itself
	hand(a, b)
	both := list(b)
	if both.Env.Seq <= first.Env.Seq {
		t.Fatalf("seq %d did not grow from %d", both.Env.Seq, first.Env.Seq)
	}
	if !both.Contains(a.device.Public()) || !both.Contains(b.device.Public()) {
		t.Fatal("the second device wiped the first from the list, or is not in it")
	}
	if r := b.rt.DeviceRole(); r.Writer || r.Primary || !r.Listed || r.Devices != 2 {
		t.Fatalf("the second device: %+v", r)
	}
	// the first device sees the new list and keeps writing
	hand(b, a)
	if r := a.rt.DeviceRole(); !r.Writer || !r.Primary || r.Devices != 2 {
		t.Fatalf("the first device after the list grew: %+v", r)
	}
	if got := list(a).Env.Seq; got != both.Env.Seq {
		t.Fatalf("the first device re-signed the list (seq %d, not %d)", got, both.Env.Seq)
	}

	// a device that has not caught up with the primary one cannot take its place
	if err := b.rt.MakeDevicePrimary(); !errors.Is(err, node.ErrNotCaughtUp) {
		t.Fatalf("the switch without a caught-up log: %v", err)
	}
	if r := b.rt.DeviceRole(); r.Writer || r.Primary {
		t.Fatalf("a refused switch changed the role: %+v", r)
	}
	// the person makes the second device the main one
	b.rt.SetCaughtUpCheck(func() bool { return true })
	if err := b.rt.MakeDevicePrimary(); err != nil {
		t.Fatal(err)
	}
	swapped := list(b)
	if swapped.Env.Seq <= both.Env.Seq || !swapped.Contains(a.device.Public()) {
		t.Fatalf("the switch: seq %d after %d, first still listed: %v", swapped.Env.Seq, both.Env.Seq, swapped.Contains(a.device.Public()))
	}
	if r := b.rt.DeviceRole(); !r.Writer || !r.Primary {
		t.Fatalf("the second device after the switch: %+v", r)
	}
	hand(b, a)
	if r := a.rt.DeviceRole(); r.Writer || r.Primary || !r.Listed || r.Devices != 2 {
		t.Fatalf("the first device after the switch: %+v", r)
	}
}
