package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Deleting the open profile removes its directory, the v2 store with it, and leaves none of its
// long-term keys in memory.
func TestDeletingTheOpenProfileLeavesNoFilesAndNoKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	app := NewApp()
	app.ctx = context.Background()
	app.SelectProfile("gone")
	if _, err := app.Register("right-pass", ""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".echofog", "profiles", "gone")
	if err := os.MkdirAll(filepath.Join(dir, "v2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "v2", "data"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	open := app.getAPI()
	if !open.KeysInMemory() {
		t.Fatal("the open profile holds no keys: the check below would prove nothing")
	}

	if err := app.DeleteProfile("gone", "right-pass"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the profile directory is still there: %v", err)
	}
	if open.KeysInMemory() {
		t.Fatal("the keys of the deleted profile are still in memory")
	}
}

// A deletion refused for the password leaves the open session as it was, keys and files.
func TestARefusedDeletionKeepsTheKeysOfTheOpenProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	app := NewApp()
	app.ctx = context.Background()
	app.SelectProfile("kept")
	if _, err := app.Register("right-pass", ""); err != nil {
		t.Fatal(err)
	}
	defer app.Logout()
	open := app.getAPI()

	if err := app.DeleteProfile("kept", "typo-pass"); err == nil {
		t.Fatal("a wrong password deleted the profile")
	}
	if !open.KeysInMemory() {
		t.Fatal("a refused deletion wiped the keys of the open session")
	}
	if app.getAPI() != open {
		t.Fatal("a refused deletion closed the session")
	}
	if _, err := os.Stat(filepath.Join(home, ".echofog", "profiles", "kept")); err != nil {
		t.Fatalf("the profile directory: %v", err)
	}
}
