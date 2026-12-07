package node_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The probes of the review of 1047, 1047b and 1054, and the rules of the device list (objects.md §6).

// 1047, probe 1: the phrase is restored somewhere without the directory. Such a profile signs nothing, and a list of it
// alone (an older build) is not taken: nobody loses the account to it.
func TestARestoreElsewhereRemovesNobody(t *testing.T) {
	w := newRevokeWorld(t)
	c := w.another(node.RestoredKey)
	if got := w.list(c); got != nil {
		t.Fatalf("a restored profile signed a list of %d devices", len(got.Devices()))
	}
	if r := c.rt.DeviceRole(); r.Writer || r.Primary || r.Listed {
		t.Fatalf("a restored profile: %+v", r)
	}
	if err := c.rt.MakeDevicePrimary(); err == nil {
		t.Fatal("a device that is not the primary one made itself primary")
	}
	alone := w.sign(forged{by: c, seq: w.list(w.a).Env.Seq + 10, devices: []keys.AKey{c.device.Public()}})
	w.refuse(w.a, alone, "a list of a restored profile, at the primary device")
	w.refuse(w.b, alone, "a list of a restored profile, at the copy")
}

// 1047, probe 2: a device that was long off signs an old list again.
func TestAnOldListRenewedRemovesNobody(t *testing.T) {
	w := newRevokeWorld(t)
	d := w.linked()
	w.hand(w.a, w.b)
	old := w.sign(forged{by: d, known: w.list(d), devices: []keys.AKey{w.a.device.Public(), d.device.Public()}})
	w.refuse(w.b, old, "an old list signed again by another device")
}

// Only the primary device renews: another one keeps the list it has, expired or not.
func TestOnlyThePrimaryDeviceRenews(t *testing.T) {
	w := newRevokeWorld(t)
	short := w.sign(forged{by: w.a, known: w.list(w.a), life: time.Hour, devices: []keys.AKey{w.a.device.Public(), w.b.device.Public()}})
	w.give(w.b, short)
	if got := w.list(w.b); !bytes.Equal(got.Env.Raw, short) {
		t.Fatalf("another device signed the list anew (%d)", got.Env.Seq)
	}
	w.give(w.a, short)
	if got := w.list(w.a); bytes.Equal(got.Env.Raw, short) || !bytes.Equal(got.By(), w.a.device.Public()) {
		t.Fatal("the primary device did not renew")
	}
}

// A list that merely lacks a device removes nobody: it waits.
func TestAListThatOnlyLacksADeviceErasesNothing(t *testing.T) {
	w := newRevokeWorld(t)
	w.give(w.b, w.sign(forged{by: w.a, known: w.list(w.a), devices: []keys.AKey{w.a.device.Public()}}))
	mustStay(t, w.b, "a list without it")
	if r := w.b.rt.DeviceRole(); r.Writer || r.Listed {
		t.Fatalf("a device that is not in the list: %+v", r)
	}
	if got := w.list(w.b); got.Contains(w.b.device.Public()) {
		t.Fatal("a copy that is not in the list signed itself in instead of waiting")
	}
}

// 1047b: a device takes the account over; a list from before, renewed, does not undo it.
func TestAnOldListDoesNotUndoATakeover(t *testing.T) {
	w := newRevokeWorld(t)
	old := w.list(w.a)
	c := w.another(node.RestoredKey)
	w.hand(w.a, c)
	if err := c.rt.ResetDevices(); err != nil {
		t.Fatal(err)
	}
	reset := w.list(c)
	if reset.ResetSeq() == 0 || reset.ResetSeq() > reset.Env.Seq || !bytes.Equal(reset.Primary(), c.device.Public()) {
		t.Fatalf("reset_seq %d in a list of %d", reset.ResetSeq(), reset.Env.Seq)
	}
	for _, d := range old.Devices() {
		for _, mine := range reset.Devices() {
			if mine.GetLane() <= d.GetLane() {
				t.Fatalf("the new primary device writes in lane %d, %d was given out", mine.GetLane(), d.GetLane())
			}
		}
	}
	renewed := w.sign(forged{by: w.a, known: old, seq: reset.Env.Seq + 10, devices: []keys.AKey{w.a.device.Public(), w.b.device.Public()}})
	w.refuse(c, renewed, "an old list renewed after the takeover")
	w.give(w.b, reset.Env.Raw)
	if !w.b.rt.RevokedCopy() {
		t.Fatal("a device from before the takeover stayed")
	}
	w.give(w.a, reset.Env.Raw)
	if !w.a.rt.Revoked() {
		t.Fatal("the old primary device stayed")
	}
	mustStay(t, c, "its own takeover")

	// what is signed next goes above the number of a list that was refused
	if _, err := c.rt.AddLinkedDevice(w.another(node.LinkedKey).device.Public()); err != nil {
		t.Fatal(err)
	}
	if got := w.list(c); got.Env.Seq <= reset.Env.Seq+10 {
		t.Fatalf("seq %d is not above the refused %d", got.Env.Seq, reset.Env.Seq+10)
	}
}

func TestALinkedCopyDoesNotTakeOver(t *testing.T) {
	w := newRevokeWorld(t)
	if err := w.b.rt.ResetDevices(); !errors.Is(err, node.ErrLinkedCopy) {
		t.Fatalf("a linked copy: %v", err)
	}
}

// A restored profile that never saw the list takes over: it knows no removals, and is taken all the same (they are kept
// by the readers).
func TestATakeoverNeedsNotKnowTheRemovals(t *testing.T) {
	w := newRevokeWorld(t)
	e := w.linked()
	if err := w.a.rt.RevokeDevice(e.device.Public()); err != nil {
		t.Fatal(err)
	}
	w.hand(w.a, w.b)
	c := w.another(node.RestoredKey)
	time.Sleep(9 * time.Second) // lists are numbered by the second, one more for each further one in it
	if err := c.rt.ResetDevices(); err != nil {
		t.Fatal(err)
	}
	w.give(w.b, w.list(c).Env.Raw)
	if !w.b.rt.RevokedCopy() {
		t.Fatal("the takeover was not taken")
	}
}

// B1: the primary role is handed over twice; a reader that saw neither follows the chain.
func TestAReaderFollowsTheChainOfHandovers(t *testing.T) {
	w := newRevokeWorld(t)
	c := w.linked()
	w.hand(w.a, w.b)
	reader := objects.NewCardBook()
	late := objects.NewCardBook()
	for _, book := range []*objects.CardBook{reader, late} {
		if err := book.AddDeviceList(w.list(w.a)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.a.rt.HandOverPrimary(c.device.Public()); err != nil {
		t.Fatal(err)
	}
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); !errors.Is(err, node.ErrNotPrimary) {
		t.Fatalf("the former primary device still signs: %v", err)
	}
	w.hand(w.a, c)
	if r := c.rt.DeviceRole(); !r.Primary || !r.Writer {
		t.Fatalf("the new primary device: %+v", r)
	}
	if got := w.list(c); !bytes.Equal(got.By(), c.device.Public()) {
		t.Fatal("the new primary device did not sign the list: a first meeting would refuse it")
	}
	if err := reader.AddDeviceList(w.list(c)); err != nil {
		t.Fatalf("after one handover: %v", err)
	}
	if err := c.rt.HandOverPrimary(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	w.hand(c, w.b)
	last := w.list(w.b)
	for name, book := range map[string]*objects.CardBook{"saw the first handover": reader, "saw neither": late, "never met": objects.NewCardBook()} {
		if err := book.AddDeviceList(last); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// 1054: a removed device holds the account key. Its lists are not taken, whatever they say.
func TestAListOfARemovedDeviceIsRefused(t *testing.T) {
	w := newRevokeWorld(t)
	before := w.list(w.a)
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	now := w.list(w.a)
	x := w.another(node.LinkedKey)
	a, b := w.a.device.Public(), w.b.device.Public()
	w.refuse(w.a, w.sign(forged{by: w.b, known: before, seq: now.Env.Seq + 10, devices: []keys.AKey{a, x.device.Public()}}), "B adds a device")
	w.refuse(w.a, w.sign(forged{by: w.b, known: before, seq: now.Env.Seq + 20, devices: []keys.AKey{x.device.Public()}, removed: []keys.AKey{a}}), "B removes the primary device")
	w.refuse(w.a, w.sign(forged{by: w.b, known: now, seq: now.Env.Seq + 30, takeover: true, devices: []keys.AKey{b}}), "B takes over with the removed key")
	w.refuse(w.a, w.sign(forged{by: w.a, known: now, seq: now.Env.Seq + 40, devices: []keys.AKey{a, b}}), "a list that brings B back")

	// the limit of one account key on every device (threat model): with a new key the holder of it takes over
	w.give(w.a, w.sign(forged{by: x, known: now, seq: now.Env.Seq + 50, takeover: true, devices: []keys.AKey{x.device.Public()}}))
	if !w.a.rt.Revoked() {
		t.Fatal("a takeover with a new key was not taken")
	}
}

func TestAListOfMoreThan64RemovalsIsNotSigned(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	var gone [][]byte
	for len(gone) < 65 {
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		gone = append(gone, d.Public())
		d.Destroy()
	}
	entries := []identity.DeviceEntry{{Key: tw.Device.Public(), Added: time.Now(), Primary: true}}
	until := uint64(time.Now().Add(identity.DeviceListLifetime).Unix())
	if _, err := tw.Account.SealDeviceListWith(100, until, entries, gone[:64], 0); err != nil {
		t.Fatalf("64 removals: %v", err)
	}
	if _, err := tw.Account.SealDeviceListWith(100, until, entries, gone, 0); err == nil {
		t.Fatal("65 removals were signed")
	}
}
