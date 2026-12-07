package chatcrypto

import (
	"bytes"
	"strings"
	"testing"
)

// A damaged prekey cannot be had from anybody else: it is an error that says so, and it is left as it is.
func TestCorruptPrekey(t *testing.T) {
	for _, name := range []string{"spk:current", "kem:current"} {
		u := newUser(t, newClock())
		if _, err := u.c.Prekeys(); err != nil {
			t.Fatal(err)
		}
		bad := []byte("not a key at all")
		if err := u.st.Store(KeysNamespace).Put([]byte(name), bad); err != nil {
			t.Fatal(err)
		}
		if name == "kem:current" {
			// the public half would answer for it until it grows old
			if err := u.st.Store(KeysNamespace).Delete([]byte("kem:pub")); err != nil {
				t.Fatal(err)
			}
		}
		u.restart()
		_, err := u.c.Prekeys()
		if err == nil || !strings.Contains(err.Error(), "damaged") {
			t.Fatalf("%s: Prekeys: %v, want an error that says the key is damaged", name, err)
		}
		if b, err := u.st.Store(KeysNamespace).Get([]byte(name)); err != nil || !bytes.Equal(b, bad) {
			t.Fatalf("%s: the record was written over (%v)", name, err)
		}
	}
}
