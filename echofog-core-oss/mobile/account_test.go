package mobile

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The phrase of the vector of pkg/node/restore_identity_test.go and the node it gives
// (identity_vector_test.go): public, nobody's account.
const (
	vectorPhrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	vectorNode   = "dc511d691815e1af2a0549ab64aecc244f932315e4d6da979f920c2861455b0e"
)

func hasAccount(t *testing.T, dir string) bool {
	t.Helper()
	has, err := HasAccount(dir)
	if err != nil {
		t.Fatalf("HasAccount: %v", err)
	}
	return has
}

// The host's own screens check a typed phrase while it is typed; what is wrong comes back as a code
// the host has its own words for, and never repeats a word of the phrase.
func TestATypedPhraseIsChecked(t *testing.T) {
	for typed, want := range map[string]string{
		vectorPhrase: "",
		"  Abandon abandon\nabandon abandon abandon abandon abandon abandon abandon abandon abandon  ABOUT ": "",
		"":                        "count:0",
		"abandon abandon abandon": "count:3",
		strings.Replace(vectorPhrase, "about", "abuot", 1):                 "word:12",
		strings.Replace(vectorPhrase, "abandon abandon", "abandon zzz", 1): "word:2",
		strings.Replace(vectorPhrase, "about", "abandon", 1):               "checksum",
	} {
		if got := CheckPhrase(typed); got != want {
			t.Errorf("CheckPhrase(%d words) = %q, want %q", len(strings.Fields(typed)), got, want)
		}
	}
}

// A clean install has no account until the user makes one: from a new phrase shown on the host's
// screen, or from one typed there. It is sealed by the keystore once and never replaced.
func TestTheAccountIsMadeOnceFromAPhrase(t *testing.T) {
	dir, ss := filepath.Join(t.TempDir(), "core"), &xorStore{} // not made yet, as on a first start
	if hasAccount(t, dir) {
		t.Fatal("an account in an empty install")
	}
	if err := CreateAccount(dir, "abandon abandon", ss); err == nil || strings.Contains(err.Error(), "abandon") {
		t.Fatalf("a short phrase: %v", err)
	}
	if err := CreateAccount(dir, vectorPhrase, nil); err == nil {
		t.Fatal("an account was made without a keystore: nothing would keep it")
	}
	if hasAccount(t, dir) || ss.wraps != 0 {
		t.Fatal("a refused phrase left something behind")
	}

	typed := "  ABANDON abandon abandon abandon abandon abandon\nabandon abandon abandon abandon abandon   about\n"
	if err := CreateAccount(dir, typed, ss); err != nil {
		t.Fatal(err)
	}
	if !hasAccount(t, dir) {
		t.Fatal("no account after it was made")
	}
	if string(ss.last) != vectorPhrase {
		t.Fatal("the sealed phrase is not the normalized one")
	}
	sealed, err := os.ReadFile(filepath.Join(dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("abandon")) {
		t.Fatal("the phrase is on disk in clear")
	}
	other, err := NewMnemonic()
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateAccount(dir, other, ss); err == nil {
		t.Fatal("a second account replaced the first")
	}
	if now, err := os.ReadFile(filepath.Join(dir, identityFile)); err != nil || !bytes.Equal(now, sealed) {
		t.Fatalf("the account file changed: %v", err)
	}

	// the node that starts is the account of the phrase, the same as on the desktop
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()
	if got := call(t, "self", "{}")["node"]; got != vectorNode {
		t.Fatalf("node = %v, want the vector's", got)
	}
	// nothing is made under a running node, in its directory or another
	if err := CreateAccount(t.TempDir(), other, ss); err == nil {
		t.Fatal("an account was made while a node runs")
	}
}
