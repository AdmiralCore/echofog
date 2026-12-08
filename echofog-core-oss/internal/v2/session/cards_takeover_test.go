package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Lists are ordered by the last takeover first and the number second (objects.md §6): a takeover numbered below the list
// held is taken, and the list from before it, though numbered higher, never comes back, also after a restart.
func TestATakeoverIsOrderedBeforeTheNumber(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	taker, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(taker.Destroy)
	now := time.Now()
	sign := func(known *objects.DeviceList, seq, reset uint64, by *identity.Device) *objects.DeviceList {
		t.Helper()
		draft, err := tw.Account.SealDeviceListWith(seq, uint64(now.Add(time.Hour).Unix()),
			[]identity.DeviceEntry{{Key: by.Public(), Added: now, Primary: true}}, nil, reset)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := tw.Account.SignDeviceList(draft, known, by)
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyDeviceList(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	for _, at := range []uint64{6, 10} { // below the number held, and equal to it
		held := sign(nil, 10, 0, tw.Device)
		takeover := sign(nil, at, at, taker)
		kv := newMemKV()
		book, err := session.OpenCardBook(kv)
		if err != nil {
			t.Fatal(err)
		}
		is := func(want *objects.DeviceList, when string) {
			t.Helper()
			if got := book.DeviceList(held.NodeID); got == nil || got.Env.ID() != want.Env.ID() {
				t.Fatalf("takeover at %d, %s: the book holds %d/%d", at, when, got.Env.Seq, got.ResetSeq())
			}
		}
		if err := book.AddDeviceList(held); err != nil {
			t.Fatal(err)
		}
		if err := book.AddDeviceList(takeover); err != nil {
			t.Fatalf("takeover at %d: %v", at, err)
		}
		is(takeover, "taken")
		_ = book.AddDeviceList(held)
		_ = book.AddDeviceList(sign(held, 20, 0, tw.Device))
		is(takeover, "after the lists from before it")
		if book, err = session.OpenCardBook(kv); err != nil {
			t.Fatal(err)
		}
		is(takeover, "after a restart")
		_ = book.AddDeviceList(held)
		is(takeover, "the old list after a restart")
		next := sign(takeover, 21, takeover.ResetSeq(), taker)
		if err := book.AddDeviceList(next); err != nil {
			t.Fatal(err)
		}
		is(next, "the next list of the new primary device")
	}
}
