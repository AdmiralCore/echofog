package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// 1087: the book tells when an account's list gains a device; the first list and a renewal tell nothing.
func TestTheCardBookTellsOfANewDeviceOfAnAccount(t *testing.T) {
	now := time.Now()
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	second, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	list := func(d *identity.Device, seq uint64) *objects.DeviceList {
		raw, err := tw.Account.SealSingleDeviceList(d, seq, now)
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyDeviceList(raw, now)
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	book, err := session.OpenCardBook(newMemKV())
	if err != nil {
		t.Fatal(err)
	}
	var told [][32]byte
	book.OnNewDevice(func(node [32]byte) { told = append(told, node) })
	for _, dl := range []*objects.DeviceList{list(tw.Device, 1), list(tw.Device, 2)} {
		if err := book.AddDeviceList(dl); err != nil {
			t.Fatal(err)
		}
	}
	if len(told) != 0 {
		t.Fatalf("a first list or a renewal told %d times", len(told))
	}
	changed := list(second, 3)
	if err := book.AddDeviceList(changed); err != nil {
		t.Fatal(err)
	}
	_ = book.AddDeviceList(changed)
	if len(told) != 1 || told[0] != changed.NodeID {
		t.Fatalf("told %d times", len(told))
	}
}
