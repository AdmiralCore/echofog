package mobile

import (
	"encoding/hex"
	"testing"
)

// A phrase gives one account on the phone and on the computer: the node ID pinned here is the one
// the desktop gets when it restores the same phrase (pkg/node, restore_identity_test.go).
func TestAppPhraseGivesTheDesktopAccount(t *testing.T) {
	const (
		phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
		nodeID = "dc511d691815e1af2a0549ab64aecc244f932315e4d6da979f920c2861455b0e"
	)
	acc, err := loadAccount(config{Mnemonic: phrase}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Destroy()
	id := acc.NodeID()
	if got := hex.EncodeToString(id[:]); got != nodeID {
		t.Fatalf("node id %s", got)
	}
}
