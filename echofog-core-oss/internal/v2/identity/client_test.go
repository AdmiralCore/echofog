package identity_test

import (
	"testing"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

// The account of a client (desktop, phone, CLI node) for the standard BIP-39 test phrase, without
// a passphrase: the 64-byte seed itself is the root of the key tree.
const (
	clientIdentityPub = "289e5e82407b93d2c9ff6eaff81da2c8db971b505036fa1d72f9438531662b84"
	clientNodeID      = "dc511d691815e1af2a0549ab64aecc244f932315e4d6da979f920c2861455b0e"
)

func TestClientPhraseVector(t *testing.T) {
	a, err := identity.FromClientMnemonic(phrase, "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Destroy()
	if got := hexOf(t, a.Public()); got != "01"+clientIdentityPub {
		t.Fatalf("account akey %s", got)
	}
	nodeID := a.NodeID()
	if got := hexOf(t, nodeID[:]); got != clientNodeID {
		t.Fatalf("node id %s", got)
	}
}

// The desktop keeps the root of its profile and reads it with FromMaster; a phrase gives the same
// account, with or without a passphrase, however it is typed.
func TestClientPhraseEqualsTheStoredRoot(t *testing.T) {
	for _, passphrase := range []string{"", "extra words"} {
		seed := bip39.NewSeed(phrase, passphrase)
		stored, err := identity.FromMaster(seed[:32], seed[32:], identity.DefaultAccount)
		if err != nil {
			t.Fatal(err)
		}
		typed, err := identity.FromClientMnemonic("  "+"ABANDON"+phrase[len("abandon"):]+"\n", passphrase)
		if err != nil {
			t.Fatal(err)
		}
		if typed.NodeID() != stored.NodeID() {
			t.Fatalf("passphrase %q: the phrase and the stored root give different accounts", passphrase)
		}
		stored.Destroy()
		typed.Destroy()
	}
}

func TestClientPhraseRefusesABadPhrase(t *testing.T) {
	if _, err := identity.FromClientMnemonic("abandon abandon", ""); err == nil {
		t.Fatal("two words are not a phrase")
	}
}
