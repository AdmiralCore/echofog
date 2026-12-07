package mobile

import (
	"testing"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

// The root a phone hands to a device being linked makes the very account the phrase makes.
func TestLinkRootMakesTheAccountOfThePhrase(t *testing.T) {
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	want, err := identity.FromClientMnemonic(phrase, "")
	if err != nil {
		t.Fatal(err)
	}
	root := bip39.NewSeed(phrase, "")
	got, err := identity.FromMaster(root[:32], root[32:], identity.DefaultAccount)
	if err != nil {
		t.Fatal(err)
	}
	if got.NodeID() != want.NodeID() {
		t.Fatal("the root makes another account")
	}
}
