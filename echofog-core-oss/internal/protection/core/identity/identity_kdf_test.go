package identity

import (
	"testing"

	"github.com/awnumar/memguard"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"
)

// An identity root sealed at the old password setting (Argon2id t=1) still opens, and the
// unlock seals it again at the current one; it opens just the same afterwards.
func TestIdentityRootSealedAtTheOldSettingIsUpgraded(t *testing.T) {
	memguard.CatchInterrupt()
	defer memguard.Purge()

	st := NewMockStorage()
	im := newIdentityManager(st)
	mnemonic := []byte("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about")
	if err := im.RestoreFromMnemonic(append([]byte(nil), mnemonic...), []byte("x")); err != nil {
		t.Fatal(err)
	}
	want, _ := im.GetOwnPeerID()
	pass := []byte("old-setting-pass")
	if err := im.SaveToStorage(append([]byte(nil), pass...)); err != nil {
		t.Fatal(err)
	}
	im.PanicButton()

	// turn the stored root into the record of a build that sealed it the old way
	root := readSealed(t, st)
	if root.kdf != kdfNow || root.version != rootBound {
		t.Fatalf("a new root is sealed at %+v version %d", root.kdf, root.version)
	}
	plain, err := root.open(root.passwordKey(pass))
	if err != nil {
		t.Fatal(err)
	}
	root.kdf = kdfFirst
	aead, _ := chacha20poly1305.NewX(root.passwordKey(pass))
	raw, _ := proto.Marshal(&IdentityKeysInStorage{
		EncryptedData: aead.Seal(nil, root.nonce, plain, nil), Salt: root.salt, Nonce: root.nonce, Algorithm: kdfT1,
	})
	if err := st.Set([]byte(RootRecordKey), raw); err != nil {
		t.Fatal(err)
	}

	im2 := newIdentityManager(st)
	if err := im2.LoadFromStorage(append([]byte(nil), pass...)); err != nil {
		t.Fatalf("the old root did not open: %v", err)
	}
	if got, _ := im2.GetOwnPeerID(); got != want {
		t.Fatal("the old root opened to another identity")
	}
	if up := readSealed(t, st); up.kdf != kdfNow {
		t.Fatalf("after unlock the root is still sealed at %+v", up.kdf)
	}

	im3 := newIdentityManager(st)
	if err := im3.LoadFromStorage(append([]byte(nil), pass...)); err != nil {
		t.Fatalf("the re-sealed root did not open: %v", err)
	}
	if got, _ := im3.GetOwnPeerID(); got != want {
		t.Fatal("the re-sealed root opened to another identity")
	}
}

func readSealed(t *testing.T, st interface{ Get([]byte) ([]byte, error) }) *sealedRoot {
	t.Helper()
	raw, err := st.Get([]byte(RootRecordKey))
	if err != nil {
		t.Fatal(err)
	}
	r, err := parseRoot(raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
