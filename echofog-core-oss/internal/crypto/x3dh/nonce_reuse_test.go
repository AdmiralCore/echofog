package x3dh

import (
	"bytes"
	"testing"

	"github.com/awnumar/memguard"
)

// A session put back from an older copy of the store (backup, damaged database) uses a message key again; the
// nonce is drawn anew for every message, so the pair (key, nonce) does not repeat.
func TestRolledBackSessionDoesNotRepeatTheNonce(t *testing.T) {
	defer memguard.Purge()
	alice, bob := newParty(t, 1), newParty(t, 1)
	sa, _ := start(t, alice, bob)

	key, err := alice.acc.StorageKey()
	if err != nil {
		t.Fatal(err)
	}
	sm := NewX3DHSessionManager(alice.st, key)
	if err := sm.Save(sa.RemotePeerID, sa); err != nil {
		t.Fatal(err)
	}
	first := send(t, sa, "same text")
	old, err := sm.Load(sa.RemotePeerID)
	if err != nil {
		t.Fatal(err)
	}
	again := send(t, old, "same text")
	if first.Header != again.Header {
		t.Fatalf("not the same place of the chain: %+v and %+v", first.Header, again.Header)
	}
	if bytes.Equal(first.Ciphertext[:24], again.Ciphertext[:24]) {
		t.Fatal("the nonce repeated under the same message key")
	}
}
