package identity_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

func verify(t *testing.T, raw []byte, now time.Time) *objects.DeviceList {
	t.Helper()
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	return dl
}

// A second device of the same phrase is written into the list beside the first, never in its place: both are listed, the
// first stays the primary one, and the number goes up (also when the second device's clock is behind).
func TestASecondDeviceIsAddedToTheListNotInstead(t *testing.T) {
	a := mustAccount(t)
	d1, d2 := mustDevice(t), mustDevice(t)
	t1 := time.Unix(1_700_000_000, 0)
	l1, err := a.IssueDeviceList(nil, d1, t1, false)
	if err != nil {
		t.Fatal(err)
	}
	first := verify(t, l1, t1)
	if !first.Contains(d1.Public()) || len(first.Devices()) != 1 || first.Devices()[0].GetFlags()&objects.DevicePrimary == 0 {
		t.Fatalf("the first list: %v", first.Devices())
	}

	t0 := t1.Add(-time.Hour) // the clock of the second device is behind
	l2, err := a.IssueDeviceList(first, d2, t0, false)
	if err != nil {
		t.Fatal(err)
	}
	second := verify(t, l2, t0)
	if !second.Contains(d1.Public()) || !second.Contains(d2.Public()) || len(second.Devices()) != 2 {
		t.Fatalf("the second list: %v", second.Devices())
	}
	if second.Env.Seq <= first.Env.Seq {
		t.Fatalf("seq %d after %d", second.Env.Seq, first.Env.Seq)
	}
	if r := identity.DeviceRole(second, d1.Public()); !r.Primary || !r.Writer || r.Devices != 2 {
		t.Fatalf("the first device: %+v", r)
	}
	if r := identity.DeviceRole(second, d2.Public()); r.Primary || r.Writer || !r.Listed || r.Devices != 2 {
		t.Fatalf("the second device must only read: %+v", r)
	}
	// the same device asking again changes nothing: the same bytes
	again, err := a.IssueDeviceList(second, d2, t0, false)
	if err != nil {
		t.Fatal(err)
	}
	if verify(t, again, t0).Env.Seq != second.Env.Seq {
		t.Fatal("a list that already holds the device was signed again")
	}
}

// "Make this device the primary one": the same devices, the other one first; the one that was primary stays listed and reads.
func TestMakingADevicePrimaryKeepsTheOthers(t *testing.T) {
	a := mustAccount(t)
	d1, d2 := mustDevice(t), mustDevice(t)
	now := time.Unix(1_700_000_000, 0)
	l1, _ := a.IssueDeviceList(nil, d1, now, false)
	l2, _ := a.IssueDeviceList(verify(t, l1, now), d2, now, false)
	two := verify(t, l2, now)

	l3, err := a.IssueDeviceList(two, d2, now.Add(time.Minute), true)
	if err != nil {
		t.Fatal(err)
	}
	three := verify(t, l3, now.Add(time.Minute))
	if three.Env.Seq <= two.Env.Seq || len(three.Devices()) != 2 {
		t.Fatalf("seq %d after %d, devices %d", three.Env.Seq, two.Env.Seq, len(three.Devices()))
	}
	r1, r2 := identity.DeviceRole(three, d1.Public()), identity.DeviceRole(three, d2.Public())
	if r1.Writer || !r1.Listed || !r2.Writer || !r2.Primary {
		t.Fatalf("roles after the change: %+v %+v", r1, r2)
	}
	n := 0
	for _, d := range three.Devices() {
		if d.GetFlags()&objects.DevicePrimary != 0 {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d primary devices", n)
	}
}

// A full list gives up its oldest non-primary entry for a new device; the device that asks and the primary stay.
func TestAFullListKeepsThePrimaryAndTheNewDevice(t *testing.T) {
	a := mustAccount(t)
	now := time.Unix(1_700_000_000, 0)
	first := mustDevice(t)
	raw, _ := a.IssueDeviceList(nil, first, now, false)
	list := verify(t, raw, now)
	for i := 1; i < identity.MaxDevices; i++ {
		raw, err := a.IssueDeviceList(list, mustDevice(t), now.Add(time.Duration(i)*time.Second), false)
		if err != nil {
			t.Fatal(err)
		}
		list = verify(t, raw, now.Add(time.Duration(i)*time.Second))
	}
	if len(list.Devices()) != identity.MaxDevices {
		t.Fatalf("%d devices", len(list.Devices()))
	}
	late := mustDevice(t)
	raw, err := a.IssueDeviceList(list, late, now.Add(time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	full := verify(t, raw, now.Add(time.Hour))
	if len(full.Devices()) != identity.MaxDevices || !full.Contains(late.Public()) || !full.Contains(first.Public()) {
		t.Fatalf("a full list: %d devices, new %v, primary %v", len(full.Devices()), full.Contains(late.Public()), full.Contains(first.Public()))
	}
}

func TestRenewingKeepsTheDevicesAndRaisesTheNumber(t *testing.T) {
	a := mustAccount(t)
	d1, d2 := mustDevice(t), mustDevice(t)
	now := time.Unix(1_700_000_000, 0)
	l1, _ := a.IssueDeviceList(nil, d1, now, false)
	l2, _ := a.IssueDeviceList(verify(t, l1, now), d2, now, false)
	two := verify(t, l2, now)
	later := now.Add(25 * 24 * time.Hour)
	raw, err := a.RenewDeviceList(two, later)
	if err != nil {
		t.Fatal(err)
	}
	renewed := verify(t, raw, later)
	if renewed.Env.Seq <= two.Env.Seq || renewed.Env.NotAfter <= two.Env.NotAfter || len(renewed.Devices()) != 2 ||
		!identity.DeviceRole(renewed, d1.Public()).Primary || identity.DeviceRole(renewed, d2.Public()).Writer {
		t.Fatalf("renewed %+v", renewed.Env)
	}
}

// The rule of who writes, at its edges: a list that names no primary device lets every listed device write (nobody is
// ahead of another), and a device that is not in the list never writes.
func TestWhoWritesAtTheEdgesOfTheList(t *testing.T) {
	a := mustAccount(t)
	d1, d2, out := mustDevice(t), mustDevice(t), mustDevice(t)
	now := time.Unix(1_700_000_000, 0)
	raw, err := a.SealDeviceList(1, uint64(now.Add(identity.DeviceListLifetime).Unix()), []identity.DeviceEntry{
		{Key: d1.Public(), Added: now}, {Key: d2.Public(), Added: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	dl := verify(t, raw, now)
	for _, d := range []*identity.Device{d1, d2} {
		if r := identity.DeviceRole(dl, d.Public()); !r.Listed || r.Primary || !r.Writer {
			t.Fatalf("a listed device of a list without a primary one: %+v", r)
		}
	}
	if r := identity.DeviceRole(dl, out.Public()); r.Listed || r.Writer || r.Primary {
		t.Fatalf("a device outside the list: %+v", r)
	}
	// with a primary one named, only that one writes
	raw, err = a.SealDeviceList(2, uint64(now.Add(identity.DeviceListLifetime).Unix()), []identity.DeviceEntry{
		{Key: d1.Public(), Added: now, Primary: true}, {Key: d2.Public(), Added: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	dl = verify(t, raw, now)
	if r := identity.DeviceRole(dl, d2.Public()); r.Writer {
		t.Fatalf("a second device beside a named primary one writes: %+v", r)
	}
	if r := identity.DeviceRole(dl, d1.Public()); !r.Writer || !r.Primary {
		t.Fatalf("the primary one: %+v", r)
	}
}
