package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// registeredAndClosed makes a profile in a home of its own and logs out of it.
func registeredAndClosed(t *testing.T, name string) (*App, string) {
	t.Helper()
	home := t.TempDir()
	for _, v := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(v, home)
	}
	app := NewApp()
	app.ctx = context.Background()
	app.SelectProfile(name)
	if _, err := app.Register("right-pass", ""); err != nil {
		t.Fatal(err)
	}
	app.Logout()
	return app, filepath.Join(home, ".echofog", "profiles", name)
}

func cutKeyFile(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "identity.efk")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data[:len(data)/2], 0o600); err != nil {
		t.Fatal(err)
	}
}

func stays(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the profile directory: %v", err)
	}
}

// A damaged key file takes no password: it is said so, not counted as a wrong one, and the profile
// goes when its name is typed.
func TestAProfileWithADamagedKeyIsRemovedByItsName(t *testing.T) {
	app, dir := registeredAndClosed(t, "broken")
	cutKeyFile(t, dir)

	if !app.ProfileKeyDamaged("broken") {
		t.Fatal("the damage is not reported")
	}
	for i := 0; i < 2*pwFreeTries; i++ {
		err := app.DeleteProfile("broken", "right-pass")
		if err == nil || !strings.Contains(err.Error(), "key file is damaged") {
			t.Fatalf("try %d: %v", i, err)
		}
	}
	for _, typed := range []string{"", "brok", "Broken", "broken "} {
		if err := app.DeleteDamagedProfile("broken", typed); err == nil {
			t.Fatalf("removed with %q typed", typed)
		}
		stays(t, dir)
	}
	if err := app.DeleteDamagedProfile("broken", "broken"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the profile directory is still there: %v", err)
	}
}

// Without damage the name is not enough: the password path stays the only one.
func TestASoundProfileIsNotRemovedByItsName(t *testing.T) {
	app, dir := registeredAndClosed(t, "sound")

	if app.ProfileKeyDamaged("sound") {
		t.Fatal("a sound profile is reported damaged")
	}
	if err := app.DeleteDamagedProfile("sound", "sound"); err == nil {
		t.Fatal("a sound profile was removed without its password")
	}
	stays(t, dir)
	for _, name := range []string{"..", "", "a/../sound"} {
		if err := app.DeleteDamagedProfile(name, name); err == nil {
			t.Fatalf("%q was accepted as a profile name", name)
		}
	}
	stays(t, dir)
}

// The open profile holds its keys in memory, so a file damaged under it is not a reason to remove
// it without the password.
func TestTheOpenProfileIsNotRemovedByItsName(t *testing.T) {
	app, dir := registeredAndClosed(t, "open")
	app.SelectProfile("open")
	if err := app.Login("right-pass"); err != nil {
		t.Fatal(err)
	}
	defer app.Logout()
	cutKeyFile(t, dir)

	if err := app.DeleteDamagedProfile("open", "open"); err == nil {
		t.Fatal("the open profile was removed")
	}
	stays(t, dir)
}
