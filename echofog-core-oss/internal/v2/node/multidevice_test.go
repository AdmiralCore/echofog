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

// two devices of the account of one phrase (MULTIDEVICE-1): the second does not wipe the first from the list and does not
// sign itself in; the first one links it, and only the first one hands the primary role over.
func TestTwoDevicesOfOnePhraseShareTheListAndOnlyOneWrites(t *testing.T) {
	w := newRevokeWorld(t)
	a := w.a
	b := w.another(node.RestoredKey)
	if a.id.NodeID != b.id.NodeID || a.id.DeviceID == b.id.DeviceID {
		t.Fatal("the test needs two devices of one account")
	}
	if r := a.rt.DeviceRole(); !r.Writer || !r.Primary || r.Devices != 2 {
		t.Fatalf("the first device: %+v", r)
	}
	first := w.list(a)
	w.hand(a, b)
	if got := w.list(b); got.Env.Seq != first.Env.Seq || got.Contains(b.device.Public()) {
		t.Fatal("the second device of the phrase signed itself into the list")
	}
	if _, err := a.rt.AddLinkedDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	// the primary device numbers the lanes, itself first
	numbered := w.list(a)
	if m, s := identity.DeviceRole(numbered, a.device.Public()).Lane, identity.DeviceRole(numbered, b.device.Public()).Lane; m != 1 || s != 3 {
		t.Fatalf("lanes %d and %d", m, s)
	}
	w.hand(a, b)
	if r := b.rt.DeviceRole(); r.Writer || r.Primary || !r.Listed || r.Lane != 3 || r.Devices != 3 {
		t.Fatalf("the second device: %+v", r)
	}
	// it does not take the role itself
	b.rt.SetCaughtUpCheck(func() bool { return true })
	if err := b.rt.MakeDevicePrimary(); !errors.Is(err, node.ErrNotCaughtUp) {
		t.Fatalf("the switch from the second device: %v", err)
	}
	if err := b.rt.HandOverPrimary(b.device.Public()); !errors.Is(err, node.ErrNotPrimary) {
		t.Fatalf("a hand over from the second device: %v", err)
	}
	// the main one hands it over
	if err := a.rt.HandOverPrimary(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	if r := a.rt.DeviceRole(); r.Writer || r.Primary || !r.Listed {
		t.Fatalf("the first device after the switch: %+v", r)
	}
	w.hand(a, b)
	if r := b.rt.DeviceRole(); !r.Writer || !r.Primary {
		t.Fatalf("the second device after the switch: %+v", r)
	}
	w.hand(b, a)
	if r := a.rt.DeviceRole(); r.Writer || r.Primary || !r.Listed || r.Devices != 3 {
		t.Fatalf("the first device after the new one signed: %+v", r)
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
		return newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
			if s.Device != seeds.Device {
				_ = c.Store.Store(node.PublishNamespace).Put([]byte(node.RestoredKey), []byte{1})
			}
		})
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
