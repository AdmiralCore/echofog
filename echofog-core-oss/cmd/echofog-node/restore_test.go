package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/identity"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/echofog/echofog-core/pkg/node"
)

// A node restored from the phrase is another device of an account that lives: it is marked, so it signs and publishes
// no device list of its own (objects.md §6). With --force nothing of the profile it replaces is left.
func TestRestoreMarksTheProfile(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(v, home)
	}
	dir := t.TempDir()
	phrase, err := identity.NewMnemonic(12)
	if err != nil {
		t.Fatal(err)
	}
	other, err := identity.NewMnemonic(12)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--mnemonic", other}, {"--mnemonic", phrase, "--force"}} {
		if code := restoreCmd(append([]string{"--data-dir", dir, "--password", "пароль проверки"}, args...)); code != 0 {
			t.Fatalf("restore: %d", code)
		}
	}
	assertRestored(t, dir, "пароль проверки")
}

func assertRestored(t *testing.T, dir, password string) {
	t.Helper()
	n, pass, err := keyFlags{dataDir: dir, password: password}.newNode()
	if err != nil {
		t.Fatal(err)
	}
	defer n.Stop()
	if err := n.Login([]byte(pass)); err != nil {
		t.Fatal(err)
	}
	key, chain, err := n.V2Master()
	if err != nil {
		t.Fatal(err)
	}
	account, err := identity.FromMaster(key, chain, identity.DefaultAccount)
	if err != nil {
		t.Fatal(err)
	}
	defer account.Destroy()
	st, err := store.Open(store.Options{Dir: store.Path(filepath.Join(dir, "v2")), Key: account.StorageKey()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Store(v2node.PublishNamespace).Get([]byte(v2node.RestoredKey)); err != nil {
		t.Fatalf("the restored profile is not marked: %v", err)
	}
}

// The first start of a server with --mnemonic is a restore too.
func TestTheFirstRunWithAPhraseMarksTheProfile(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(v, home)
	}
	dir := t.TempDir()
	phrase, err := identity.NewMnemonic(12)
	if err != nil {
		t.Fatal(err)
	}
	o := parseRunFlags([]string{"--data-dir", dir, "--password", "пароль проверки", "--mnemonic", phrase})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := node.NewNode(ctx, o.config(), "echofog-node")
	openIdentity(api.NewNodeApi(n), n, o, o.keys.password)
	n.Stop()
	assertRestored(t, dir, "пароль проверки")
}
