package identity_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

func TestTheRecordOfADeviceIsReadByItsAccountAlone(t *testing.T) {
	mine, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer mine.Destroy()
	other, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Destroy()
	now := time.Now()
	card := bytes.Repeat([]byte("card"), 1000)
	dev := mine.Device.Public()
	raw, err := mine.Account.SealOwnRecord(dev, card, uint64(now.Unix()), uint64(now.Add(29*24*time.Hour).Unix()))
	if err != nil {
		t.Fatal(err)
	}
	env, err := objects.Verify(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("cardcard")) || env.SignerID() == mine.Account.NodeID() {
		t.Fatal("the record shows what is in it or whose it is")
	}
	if got, err := mine.Account.OpenOwnRecord(dev, env); err != nil || !bytes.Equal(got, card) {
		t.Fatalf("the account does not read its record: %v", err)
	}
	if _, err := other.Account.OpenOwnRecord(dev, env); err == nil {
		t.Fatal("another account read it")
	}
}

func TestTheSignatureOfTheSigningDeviceIsChecked(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer tw.Destroy()
	now := time.Now()
	plain, err := tw.DeviceList(1, now)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := tw.Account.CountersignDeviceList(plain, tw.Device)
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(signed, now)
	if err != nil || !dl.By().Equal(tw.Device.Public()) {
		t.Fatalf("by: %v", err)
	}
	// the account signs the same by_sig under another number: it was not made for this list
	var moved []byte
	err = tw.Account.WithSigner(func(s *keys.Signer) error {
		moved, err = objects.SealDeviceList(s, dl.Env.Seq+1, dl.Env.NotAfter, dl.Body)
		return err
	})
	if err == nil {
		t.Fatalf("a signature of the device made for another list passed: %d bytes", len(moved))
	}
}
