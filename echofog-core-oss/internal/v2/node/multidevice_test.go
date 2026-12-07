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
	// the primary device numbers the lanes, itself first; the second one takes its number from that list
	numbered := list(a)
	if m, s := identity.DeviceRole(numbered, a.device.Public()).Lane, identity.DeviceRole(numbered, b.device.Public()).Lane; m != 1 || s != 2 || numbered.Env.Seq <= both.Env.Seq {
		t.Fatalf("lanes %d and %d, seq %d after %d", m, s, numbered.Env.Seq, both.Env.Seq)
	}
	hand(a, b)
	if r := b.rt.DeviceRole(); r.Lane != 2 || r.Taken != 1<<1 {
		t.Fatalf("the second device does not see its number: %+v", r)
	}
	both = numbered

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

// The main device puts a device it links into the list (not as the primary one); a device that is not the primary one cannot.
func TestTheMainDeviceAddsALinkedDevice(t *testing.T) {
	oldIdentity, oldSeq := newIdentity, listSeq
	defer func() { newIdentity, listSeq = oldIdentity, oldSeq }()
	seeds, _ := identity.NewThrowawaySeeds()
	second, _ := identity.NewThrowawaySeeds()
	second.Account = seeds.Account
	device := func(s identity.ThrowawaySeeds) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = 1
		return newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, nil)
	}
	a, b := device(seeds), device(second)
	newDev, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer newDev.Destroy()

	before, _ := node.CurrentDeviceListForTest(a.rt)
	raw, err := a.rt.AddLinkedDevice(newDev.Public())
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old, _ := objects.VerifyDeviceList(before, time.Now())
	if dl.Env.Seq <= old.Env.Seq || !dl.Contains(a.device.Public()) || !dl.Contains(newDev.Public()) || len(dl.Devices()) != 2 {
		t.Fatalf("list after linking: seq %d (was %d), %d devices", dl.Env.Seq, old.Env.Seq, len(dl.Devices()))
	}
	if r := identity.DeviceRole(dl, newDev.Public()); r.Primary || r.Writer {
		t.Fatalf("the linked device is not to write: %+v", r)
	}
	if r := a.rt.DeviceRole(); !r.Primary || r.Lane != 1 {
		t.Fatalf("the main device lost its role or has no lane: %+v", r)
	}
	if r := identity.DeviceRole(dl, newDev.Public()); r.Lane != 2 {
		t.Fatalf("the linked device has lane %d", r.Lane)
	}
	// linking the same device again changes nothing
	again, err := a.rt.AddLinkedDevice(newDev.Public())
	if err != nil || string(again) != string(raw) {
		t.Fatalf("a second linking re-signed the list: %v", err)
	}
	// when every number has been given out, nothing more is linked
	if err := a.rt.Store(node.PublishNamespace).Put([]byte("devices-last-lane"), []byte{identity.MaxLane}); err != nil {
		t.Fatal(err)
	}
	extra, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Destroy()
	if _, err := a.rt.AddLinkedDevice(extra.Public()); !errors.Is(err, identity.ErrLanesExhausted) {
		t.Fatalf("a linking past the last number: %v", err)
	}
	// the second device of the phrase cannot link
	if err := b.rt.AddOwnDeviceListForTest(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := b.rt.AddLinkedDevice(newDev.Public()); err == nil {
		t.Fatal("a device that is not the primary one linked another")
	}
}
