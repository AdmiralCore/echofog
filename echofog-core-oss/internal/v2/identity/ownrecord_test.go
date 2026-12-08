package identity_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// The record is for one device: not for another one that holds the same account key (a removed one does).
func TestTheRecordOfADeviceIsReadByTheOneItIsFor(t *testing.T) {
	var devices [3]*identity.Device
	for i := range devices {
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		defer d.Destroy()
		devices[i] = d
	}
	from, to, removed := devices[0], devices[1], devices[2]
	account := [32]byte{7}
	now := time.Now()
	card := bytes.Repeat([]byte("card"), 1000)
	raw, err := from.SealOwnRecord(account, to.Public(), card, uint64(now.Unix()), uint64(now.Add(29*24*time.Hour).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	env, err := objects.Verify(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("cardcard")) {
		t.Fatal("the record shows what is in it")
	}
	if id, err := to.OwnRecordID(account, from.Public()); err != nil || id != env.SignerID() {
		t.Fatalf("the one it is for does not find it: %v", err)
	}
	if got, err := to.OpenOwnRecord(account, from.Public(), env); err != nil || !bytes.Equal(got, card) {
		t.Fatalf("the one it is for does not read it: %v", err)
	}
	if id, err := removed.OwnRecordID(account, from.Public()); err != nil || id == env.SignerID() {
		t.Fatalf("another device knows where it lies: %v", err)
	}
	if _, err := removed.OpenOwnRecord(account, from.Public(), env); err == nil {
		t.Fatal("another device read it")
	}
}
