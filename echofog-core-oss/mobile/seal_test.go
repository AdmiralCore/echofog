package mobile

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// recordSeal replaces the file steps of sealing with ones that say what they did, in order.
func recordSeal(t *testing.T, fail string) *[]string {
	t.Helper()
	var steps []string
	oldFile, oldDir, oldRename := syncFile, syncDir, renameFile
	t.Cleanup(func() { syncFile, syncDir, renameFile = oldFile, oldDir, oldRename })
	step := func(s string) error {
		steps = append(steps, s)
		if s == fail {
			return errors.New("disk")
		}
		return nil
	}
	syncFile = func(f *os.File) error { return step("sync " + filepath.Base(f.Name())) }
	syncDir = func(dir string) error { return step("syncdir " + filepath.Base(dir)) }
	renameFile = func(from, to string) error {
		if err := step("rename " + filepath.Base(to)); err != nil {
			return err
		}
		return os.Rename(from, to)
	}
	return &steps
}

func testPhrase(t *testing.T) string {
	t.Helper()
	p, err := NewMnemonic()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// E19-4a: the account file is on disk before it takes its name, and its name is on disk before CreateAccount
// says the account was made; so is a data directory made for it.
func TestSealingSyncsTheFileAndItsDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	steps := recordSeal(t, "")
	if err := CreateAccount(dir, testPhrase(t), &xorStore{}); err != nil {
		t.Fatal(err)
	}
	want := []string{"sync identity.sealed.tmp", "rename identity.sealed", "syncdir data", "syncdir " + filepath.Base(filepath.Dir(dir))}
	if !slices.Equal(*steps, want) {
		t.Fatalf("steps = %q, want %q", *steps, want)
	}
	// where the directory was there already, its parent has nothing new
	other := t.TempDir()
	*steps = nil
	if err := CreateAccount(other, testPhrase(t), &xorStore{}); err != nil {
		t.Fatal(err)
	}
	if want := want[:2]; !slices.Equal((*steps)[:2], want) || len(*steps) != 3 {
		t.Fatalf("steps in a directory that was there = %q", *steps)
	}
}

func TestAFileThatCannotBeSyncedMakesNoAccount(t *testing.T) {
	for _, fail := range []string{"sync identity.sealed.tmp", "rename identity.sealed"} {
		dir := t.TempDir()
		recordSeal(t, fail)
		if err := CreateAccount(dir, testPhrase(t), &xorStore{}); err == nil {
			t.Fatalf("%s failed and the account was made", fail)
		}
		if has, err := HasAccount(dir); err != nil || has {
			t.Fatalf("%s: HasAccount = %v, %v", fail, has, err)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Fatalf("%s left %v", fail, left)
		}
	}
}

// A directory that cannot be synced: the account may be there after a power cut or may not, so it is not
// called made.
func TestADirectoryThatCannotBeSyncedIsAnError(t *testing.T) {
	dir := t.TempDir()
	recordSeal(t, "syncdir "+filepath.Base(dir))
	if err := CreateAccount(dir, testPhrase(t), &xorStore{}); err == nil {
		t.Fatal("no error")
	}
}
