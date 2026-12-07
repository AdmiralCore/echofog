package mobile

import (
	"os"
	"path/filepath"
	"testing"
)

// A typed phrase is an account that lives elsewhere too: the profile is marked, a new account is not.
func TestOnlyATypedPhraseMarksTheProfileRestored(t *testing.T) {
	phrase, err := NewMnemonic()
	if err != nil {
		t.Fatal(err)
	}
	for _, restored := range []bool{true, false} {
		dir := t.TempDir()
		create := CreateAccount
		if restored {
			create = RestoreAccount
		}
		if err := create(dir, phrase, &xorStore{}); err != nil {
			t.Fatal(err)
		}
		_, err := os.Stat(filepath.Join(dir, restoredFile))
		if (err == nil) != restored {
			t.Fatalf("restored %v: the mark: %v", restored, err)
		}
	}
}
