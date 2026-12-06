package identity

import "testing"

// The secret of an account that a linked device receives makes the same account, and nothing else passes for one.
func TestLinkSecretMakesTheSameAccount(t *testing.T) {
	a, err := FromMnemonicIndex(masterPhrase, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := a.LinkSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, err := AccountFromLinkSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	if b.NodeID() != a.NodeID() || string(b.Public()) != string(a.Public()) {
		t.Fatal("another account came out")
	}
	msg := []byte("x")
	sig, err := b.Sign(msg)
	if err != nil || len(sig) == 0 {
		t.Fatalf("the rebuilt account cannot sign: %v", err)
	}
	if _, err := AccountFromLinkSecret(secret[:len(secret)-1]); err == nil {
		t.Fatal("a short secret was taken")
	}
}
