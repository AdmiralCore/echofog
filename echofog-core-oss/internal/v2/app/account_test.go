package app_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// ACCOUNT-EXPORT-1: the copy of an account brings back what the recovery phrase does not.

// freshOf is the same account (same keys) on a new profile: nothing of the old stores is there.
func freshOf(t *testing.T, g *gNode) *app.App {
	t.Helper()
	w := g.world
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); sk.Destroy() })
	port := &gPort{w: w, self: g.node}
	sign := func(b []byte) ([]byte, error) { return ed25519.Sign(g.priv, b), nil }
	rg := newRig(t, app.ModePublic)
	book, err := app.NewGroupBook(app.BookConfig{Pub: g.pub, Sign: sign, Store: newKV(), Clock: w.clk})
	if err != nil {
		t.Fatal(err)
	}
	eng, err := convsync.New(convsync.Config{
		Pub: g.pub, Sign: sign, Store: groupLogStore(newKV()), IDs: ids, Net: engNet{port}, Dir: w,
		Rules: book.Rules(), Groups: book.Conv, Members: book.Members, SharedGroups: book.SharedGroups, Now: w.clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := app.New(app.Config{
		Runtime: rg.rt, Links: rg.ln, Store: rg.kv, Clock: w.clk, Self: g.node, Mode: app.ModePublic, Version: "0.3.0",
		Convs: eng, Groups: book, Chat: port, DoorSign: sign, DoorPub: g.pub, Prefs: convsync.NewPrefs(newKV()),
		PubOf: func(ctx context.Context, n [32]byte) ([32]byte, error) { return w.Pub(ctx, n) },
	})
	if err != nil {
		t.Fatal(err)
	}
	w.nodes[g.node] = &gNode{pub: g.pub, priv: g.priv, node: g.node, eng: eng, app: a, book: book, rig: rg, bookStore: newKV(), world: w}
	return a
}

// aliceWithHerLife is an account with a profile, two contacts, two spaces and choices of notification.
func aliceWithHerLife(t *testing.T) (*gWorld, []*gNode, string, string) {
	t.Helper()
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	alice.befriend(t, bob)
	if err := alice.app.SetAlias(bob.nodeHex(), "Борис с работы"); err != nil {
		t.Fatal(err)
	}
	alice.befriend(t, carol)
	second, err := alice.app.CreateGroup(ctx, "Друзья", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.app.SetChatNotify(gref(id, ""), app.NotifyMentions); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.ChatMuteUntil(gref(second.ID, ""), testNow.Unix()+3600); err != nil {
		t.Fatal(err)
	}
	return w, ns, id, second.ID
}

func TestACopyOfTheAccountComesBackToAFreshProfile(t *testing.T) {
	w, ns, id, second := aliceWithHerLife(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "copy.fogacc")
	if err := alice.app.ExportAccount(ctx, path, "правильный пароль"); err != nil {
		t.Fatal(err)
	}
	fresh := freshOf(t, alice)
	res, err := fresh.ImportAccountFile(ctx, path, "правильный пароль")
	if err != nil {
		t.Fatal(err)
	}
	if res.Contacts != 2 || !res.Profile || res.Rules < 2 || len(res.Spaces) != 2 {
		t.Fatalf("what came back: %+v", res)
	}
	cs, err := fresh.Contacts()
	if err != nil || len(cs) != 2 {
		t.Fatalf("contacts: %+v, %v", cs, err)
	}
	names := map[string]string{}
	for _, c := range cs {
		names[c.Node] = c.Alias
	}
	if names[bob.nodeHex()] != "Борис с работы" {
		t.Fatalf("the name of a contact: %v", names)
	}
	joined, failed := fresh.RejoinSpaces(ctx, res.Spaces)
	w.drain()
	if joined != 2 || failed != 0 {
		t.Fatalf("spaces rejoined %d, failed %d", joined, failed)
	}
	if m, err := fresh.ChatNotify(gref(id, "")); err != nil || m != app.NotifyMentions {
		t.Fatalf("the choice of a chat: %q, %v", m, err)
	}
	if until, _ := fresh.ChatMutedUntil(gref(second, "")); until != testNow.Unix()+3600 {
		t.Fatalf("the silence of a chat: %d", until)
	}
	gs, err := fresh.Groups()
	if err != nil || len(gs) != 2 {
		t.Fatalf("spaces after: %+v, %v", gs, err)
	}
}

func TestImportingACopyTwiceMakesNoDoubles(t *testing.T) {
	w, ns, _, _ := aliceWithHerLife(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "copy.fogacc")
	if err := ns[0].app.ExportAccount(ctx, path, "длинный пароль"); err != nil {
		t.Fatal(err)
	}
	fresh := freshOf(t, ns[0])
	res, err := fresh.ImportAccountFile(ctx, path, "длинный пароль")
	if err != nil {
		t.Fatal(err)
	}
	fresh.RejoinSpaces(ctx, res.Spaces)
	w.drain()
	again, err := fresh.ImportAccountFile(ctx, path, "длинный пароль")
	if err != nil || again.Contacts != 0 {
		t.Fatalf("the second import: %+v, %v", again, err)
	}
	if joined, failed := fresh.RejoinSpaces(ctx, again.Spaces); joined != 0 || failed != 0 {
		t.Fatalf("the second rejoin: %d, %d", joined, failed)
	}
	cs, _ := fresh.Contacts()
	gs, _ := fresh.Groups()
	if len(cs) != 2 || len(gs) != 2 {
		t.Fatalf("after two imports: %d contacts, %d spaces", len(cs), len(gs))
	}
}

func TestACopyOpensOnlyWithItsPasswordAndItsOwnAccount(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	ctx := context.Background()
	alice, bob := ns[0], ns[1]
	path := filepath.Join(t.TempDir(), "copy.fogacc")
	if err := alice.app.ExportAccount(ctx, path, ""); !errors.Is(err, app.ErrAccountPassword) {
		t.Fatalf("a copy without a password: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a file was written without a password")
	}
	if err := alice.app.ExportAccount(ctx, path, "длинный пароль"); err != nil {
		t.Fatal(err)
	}
	fresh := freshOf(t, alice)
	for _, pw := range []string{"", "Пароль", "пароль "} {
		if _, err := fresh.ImportAccountFile(ctx, path, pw); !errors.Is(err, app.ErrAccountFile) {
			t.Fatalf("password %q: %v", pw, err)
		}
	}
	if cs, _ := fresh.Contacts(); len(cs) != 0 {
		t.Fatalf("a refused copy left %d contacts", len(cs))
	}
	// the phrase of another account: the right password, the wrong person
	if _, err := bob.app.ImportAccountFile(ctx, path, "длинный пароль"); !errors.Is(err, app.ErrAccountOther) {
		t.Fatalf("a copy of another account: %v", err)
	}
	if cs, _ := bob.app.Contacts(); len(cs) != 0 && len(cs) != 1 {
		t.Fatalf("another account took in contacts: %d", len(cs))
	}
}

func TestADamagedCopyIsRefusedAndTheFileHoldsNoSecrets(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	ctx := context.Background()
	alice := ns[0]
	path := filepath.Join(t.TempDir(), "copy.fogacc")
	if err := alice.app.ExportAccount(ctx, path, "длинный пароль"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, secret := range [][]byte{alice.priv, alice.priv.Public().(ed25519.PublicKey), []byte("Борис с работы"), []byte("Аня")} {
		if bytes.Contains(raw, secret) {
			t.Fatalf("the file shows %q", secret)
		}
	}
	fresh := freshOf(t, alice)
	bad := map[string][]byte{
		"a byte changed": append(append([]byte{}, raw[:len(raw)/2]...), append([]byte{raw[len(raw)/2] ^ 1}, raw[len(raw)/2+1:]...)...),
		"cut short":      raw[:len(raw)/2],
		"not a copy":     bytes.Repeat([]byte("x"), 200),
		"empty":          nil,
	}
	for what, b := range bad {
		p := filepath.Join(t.TempDir(), "bad")
		_ = os.WriteFile(p, b, 0o600)
		if _, err := fresh.ImportAccountFile(ctx, p, "пароль"); !errors.Is(err, app.ErrAccountFile) {
			t.Fatalf("%s: %v", what, err)
		}
	}
}

// ACCOUNT-EXPORT-HARDEN: the core keeps the password long, the copies hold few invitations, and they can be called back.
func accountInvitesOf(t *testing.T, n *gNode, id string) []app.GroupInvite {
	t.Helper()
	all, err := n.app.GroupInvites(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []app.GroupInvite
	for _, i := range all {
		if i.Label == "account" {
			out = append(out, i)
		}
	}
	return out
}

func TestTheCoreRefusesAShortPasswordOfACopy(t *testing.T) {
	_, ns, _, _ := aliceWithHerLife(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "copy.fogacc")
	for _, pw := range []string{"", "коротко", "123456789", "         "} {
		if err := ns[0].app.ExportAccount(ctx, path, pw); !errors.Is(err, app.ErrAccountPassword) {
			t.Fatalf("password %q: %v, want ErrAccountPassword", pw, err)
		}
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("a file was written for password %q", pw)
		}
	}
	if err := ns[0].app.ExportAccount(ctx, path, "1234567890"); err != nil {
		t.Fatalf("ten characters are enough: %v", err)
	}
}

func TestSeveralCopiesShareOneInvitationPerSpaceWithTwoUses(t *testing.T) {
	_, ns, id, second := aliceWithHerLife(t)
	alice := ns[0]
	ctx := context.Background()
	dir := t.TempDir()
	for i := 0; i < 3; i++ {
		if err := alice.app.ExportAccount(ctx, filepath.Join(dir, "c.fogacc"), "длинный пароль"); err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []string{id, second} {
		inv := accountInvitesOf(t, alice, g)
		if len(inv) != 1 {
			t.Fatalf("space %s holds %d invitations of copies after 3 copies, want 1", g, len(inv))
		}
		if inv[0].Uses != 2 {
			t.Fatalf("uses = %d, want 2", inv[0].Uses)
		}
	}
	if n, err := alice.app.AccountInvites(); err != nil || n != 2 {
		t.Fatalf("AccountInvites = %d, %v; want 2 (one per space)", n, err)
	}
}

func TestInvitationsOfCopiesAreCalledBackAndMadeAgainOnTheNextCopy(t *testing.T) {
	w, ns, id, second := aliceWithHerLife(t)
	alice := ns[0]
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "c.fogacc")
	if err := alice.app.ExportAccount(ctx, path, "длинный пароль"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	n, err := alice.app.RevokeAccountInvites(ctx)
	if err != nil || n != 2 {
		t.Fatalf("revoked %d, %v; want 2", n, err)
	}
	for _, g := range []string{id, second} {
		for _, i := range accountInvitesOf(t, alice, g) {
			if !i.Revoked {
				t.Fatalf("invitation %s of %s is still in force", i.Nonce, g)
			}
		}
	}
	if left, _ := alice.app.AccountInvites(); left != 0 {
		t.Fatalf("%d invitations left", left)
	}
	if err := alice.app.ExportAccount(ctx, path, "длинный пароль"); err != nil {
		t.Fatal(err)
	}
	if now, _ := alice.app.AccountInvites(); now != 2 {
		t.Fatalf("a new copy after the call-back: %d invitations, want 2 fresh ones", now)
	}
}
