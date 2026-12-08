package session_test

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// What a reader accepted is kept without end: the list after its term, and the removals after a restart, also those a
// later list no longer names.
func TestTheBookKeepsTheListAndTheRemovals(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	lost, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lost.Destroy)
	now := time.Now()
	sign := func(known *objects.DeviceList, seq uint64, removed [][]byte, keys ...*identity.Device) *objects.DeviceList {
		t.Helper()
		var entries []identity.DeviceEntry
		for i, d := range keys {
			entries = append(entries, identity.DeviceEntry{Key: d.Public(), Added: now, Primary: i == 0})
		}
		draft, err := tw.Account.SealDeviceListWith(seq, uint64(now.Add(time.Hour).Unix()), entries, removed, 0)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := tw.Account.SignDeviceList(draft, known, tw.Device)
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
	first := sign(nil, 100, [][]byte{lost.Public()}, tw.Device)
	second := sign(first, 101, nil, tw.Device) // names no removal
	for _, dl := range []*objects.DeviceList{first, second} {
		if err := book.AddDeviceList(dl); err != nil {
			t.Fatal(err)
		}
	}
	later := now.Add(48 * time.Hour)
	again, err := session.OpenCardBookAt(kv, func() time.Time { return later })
	if err != nil {
		t.Fatal(err)
	}
	if got := again.DeviceList(second.NodeID); got == nil || got.Env.Seq != 101 {
		t.Fatalf("after its term the list is gone: %v", got)
	}
	if err := again.AddDeviceList(sign(second, 102, nil, tw.Device, lost)); !errors.Is(err, objects.ErrListRefused) {
		t.Fatalf("a removed device came back: %v", err)
	}
}
