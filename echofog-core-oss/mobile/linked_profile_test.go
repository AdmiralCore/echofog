package mobile

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

// MULTIDEVICE-2B-2: a phone linked to an account holds the root of its key tree, not a phrase, and is the same account.
func TestALinkedProfileIsTheSameAccountAndHasNoPhrase(t *testing.T) {
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	want, err := identity.FromClientMnemonic(phrase, "")
	if err != nil {
		t.Fatal(err)
	}
	ss := &xorStore{}
	dir := t.TempDir()
	root := bip39.NewSeed(phrase, "")
	handed := append([]byte(nil), root...)
	if err := CreateLinkedAccount(dir, handed, ss); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(handed, make([]byte, 64)) {
		t.Fatal("the root of the caller stays in memory")
	}
	if has, err := HasAccount(dir); err != nil || !has || !LinkedProfile(dir) {
		t.Fatalf("has %v linked %v: %v", has, LinkedProfile(dir), err)
	}
	if _, err := os.Stat(filepath.Join(dir, identityFile)); err == nil {
		t.Fatal("a phrase file was made for a linked profile")
	}
	if sealed, _ := os.ReadFile(filepath.Join(dir, linkedFile)); bytes.Contains(sealed, root) || bytes.Contains(sealed, []byte(hex.EncodeToString(root))) {
		t.Fatal("the root is on disk in clear")
	}

	acc, err := loadAccount(config{DataDir: dir}, ss)
	if err != nil {
		t.Fatal(err)
	}
	if acc.NodeID() != want.NodeID() {
		t.Fatal("the linked profile is another account")
	}
	// no phrase, and none is made: that would be another account
	if _, err := sealedPhrase(dir, ss); !errors.Is(err, ErrPhraseOnMainDevice) {
		t.Fatalf("the phrase of a linked profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, identityFile)); err == nil {
		t.Fatal("asking for the phrase made one")
	}
	// it can link another device: the root it gives is the same
	again, err := linkRoot(dir, ss)
	if err != nil || !bytes.Equal(again, root) {
		t.Fatalf("the root to hand on: %v", err)
	}
	// an account is never replaced, by a linking or by a phrase
	if err := CreateLinkedAccount(dir, append([]byte(nil), root...), ss); err == nil {
		t.Fatal("a second linking replaced the profile")
	}
	if err := CreateAccount(dir, phrase, ss); err == nil {
		t.Fatal("a phrase replaced the linked profile")
	}
	if err := CreateLinkedAccount(t.TempDir(), []byte("short"), ss); err == nil {
		t.Fatal("a short root was sealed")
	}
}

// The copy of the account that came with the linking is applied once the node runs, and only to the account it was made for.
func TestTheCopyOfALinkingIsAppliedToTheLinkedProfile(t *testing.T) {
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	ss := &xorStore{}
	dir := t.TempDir()
	if err := CreateLinkedAccount(dir, bip39.NewSeed(phrase, ""), ss); err != nil {
		t.Fatal(err)
	}
	startApp(t, dir, &fakeCallbacks{}, ss, "")
	defer func() { _ = Stop() }()
	self := call(t, "self", "{}")["node"].(string)
	friend := hex.EncodeToString(bytes.Repeat([]byte{7}, 32))
	good := `{"v":1,"account":"` + self + `","at":1,"name":"Аня","contacts":[{"n":"` + friend + `","a":"Борис"}]}`
	n, err := ApplyLinkedCopy([]byte(good))
	if err != nil || n != 1 {
		t.Fatalf("the copy: %d, %v", n, err)
	}
	other := `{"v":1,"account":"` + hex.EncodeToString(bytes.Repeat([]byte{9}, 32)) + `","at":1}`
	if _, err := ApplyLinkedCopy([]byte(other)); err == nil {
		t.Fatal("a copy of another account was applied")
	}
	if _, err := ApplyLinkedCopy([]byte("not a copy")); err == nil {
		t.Fatal("rubbish was applied")
	}
}

// A refused call wipes the caller's root too: the slice is never left in memory, whatever the answer.
func TestALinkedProfileRefusalWipesTheRootToo(t *testing.T) {
	ss := &xorStore{}
	root := bytes.Repeat([]byte{7}, 64)
	dir := t.TempDir()
	if err := CreateLinkedAccount(dir, append([]byte(nil), root...), ss); err != nil {
		t.Fatal(err)
	}
	again := append([]byte(nil), root...)
	if err := CreateLinkedAccount(dir, again, ss); err == nil {
		t.Fatal("a second profile was made over the first")
	}
	if !bytes.Equal(again, make([]byte, 64)) {
		t.Fatal("a refused call left the root in memory")
	}
	short := []byte("short")
	_ = CreateLinkedAccount(t.TempDir(), short, ss)
	if !bytes.Equal(short, make([]byte, len(short))) {
		t.Fatal("a refused short root stays in memory")
	}
}
