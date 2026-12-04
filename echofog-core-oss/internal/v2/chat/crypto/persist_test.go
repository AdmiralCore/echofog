package chatcrypto

import (
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/types"
)

var errDisk = errors.New("disk full")

func TestAnInitWhoseTextWasNotStoredCanBeAcceptedAgain(t *testing.T) {
	a, b, init, clock := pair(t)
	raw, err := a.c.Prekeys()
	if err != nil {
		t.Fatal(err)
	}
	pk, err := objects.VerifyPrekeys(raw, clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	id := []byte("0123456789abcdef")
	refuse := func(device, id, plain []byte) error { return errDisk }
	if _, err := b.c.AcceptPersist(pk, a.dl, id, init, refuse); !errors.Is(err, errDisk) {
		t.Fatalf("AcceptPersist: %v", err)
	}
	if _, ok := b.c.Peer(a.device()); ok {
		t.Fatal("a session without the text")
	}
	b.restart()
	var stored string
	got, err := b.c.AcceptPersist(pk, a.dl, id, init, func(device, gotID, plain []byte) error {
		if string(gotID) != string(id) || len(device) != 32 || [32]byte(device) != a.device() {
			t.Errorf("persist of %x/%x", device, gotID)
		}
		if _, ok := b.c.sm.Load(types.PeerID(a.device())); ok == nil {
			t.Error("the session is saved before the text")
		}
		stored = string(plain)
		return nil
	})
	if err != nil || string(got) != "hello" || stored != "hello" {
		t.Fatalf("the second time: %q %q %v", got, stored, err)
	}
}

func TestAMessageWhoseTextWasNotStoredCanBeOpenedAgain(t *testing.T) {
	a, b, init, _ := pair(t)
	if _, err := accept(t, b, a, init); err != nil {
		t.Fatal(err)
	}
	m, err := a.c.Encrypt(b.device(), []byte("keep me"))
	if err != nil {
		t.Fatal(err)
	}
	id := []byte("0123456789abcdef")
	if _, err := b.c.DecryptPersist(a.device(), id, m, func(_, _, _ []byte) error { return errDisk }); !errors.Is(err, errDisk) {
		t.Fatalf("DecryptPersist: %v", err)
	}
	b.restart()
	var stored string
	got, err := b.c.DecryptPersist(a.device(), id, m, func(_, _, plain []byte) error { stored = string(plain); return nil })
	if err != nil || string(got) != "keep me" || stored != "keep me" {
		t.Fatalf("the second time: %q %q %v", got, stored, err)
	}
}
