package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// A device is removed when a list of its account says so (objects.md §6): it names the key, or a takeover leaves the
// device out. A list that merely lacks it says nothing. What was removed stays removed, also after a restart.
func TestWhoTheBookCountsAsRemoved(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	var devices []*identity.Device
	for range 3 {
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Destroy)
		devices = append(devices, d)
	}
	lost, quiet, taker := devices[0], devices[1], devices[2]
	now := time.Now()
	sign := func(known *objects.DeviceList, seq, reset uint64, removed [][]byte, keys ...*identity.Device) *objects.DeviceList {
		t.Helper()
		var entries []identity.DeviceEntry
		for i, d := range keys {
			entries = append(entries, identity.DeviceEntry{Key: d.Public(), Added: now, Primary: i == 0})
		}
		draft, err := tw.Account.SealDeviceListWith(seq, uint64(now.Add(time.Hour).Unix()), entries, removed, reset)
		if err != nil {
			t.Fatal(err)
		}
		signer := keys[0]
		raw, err := tw.Account.SignDeviceList(draft, known, signer)
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyDeviceList(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	kv := newMemKV()
	book, err := session.OpenCardBook(kv)
	if err != nil {
		t.Fatal(err)
	}
	account := tw.Account.NodeID()
	is := func(when string, d *identity.Device, want bool) {
		t.Helper()
		if got := book.Revoked(account, d.ID()); got != want {
			t.Fatalf("%s: removed %v, want %v", when, got, want)
		}
	}
	take := func(dl *objects.DeviceList) {
		t.Helper()
		if err := book.AddDeviceList(dl); err != nil {
			t.Fatal(err)
		}
	}
	is("nothing held", lost, false)
	all := sign(nil, 100, 0, nil, tw.Device, lost, quiet)
	take(all)
	is("listed", lost, false)
	lacking := sign(all, 101, 0, nil, tw.Device, lost)
	take(lacking)
	is("a list that only lacks it", quiet, false)
	named := sign(lacking, 102, 0, [][]byte{lost.Public()}, tw.Device, quiet)
	take(named)
	is("named in revoked", lost, true)
	is("the one that stays", quiet, false)
	take(sign(named, 103, 0, nil, tw.Device, quiet))
	is("a later list that does not name it", lost, true)
	take(sign(nil, 200, 200, nil, taker))
	is("left out by a takeover", quiet, true)
	is("the taker", taker, false)
	if book, err = session.OpenCardBook(kv); err != nil {
		t.Fatal(err)
	}
	is("after a restart", lost, true)
	is("after a restart", quiet, true)
}
