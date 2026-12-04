package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
)

func draftKeys(t *testing.T, a *app.App) string {
	t.Helper()
	list, err := a.Drafts()
	if err != nil {
		t.Fatalf("Drafts: %v", err)
	}
	keys := []string{}
	for _, d := range list {
		keys = append(keys, d.Key)
	}
	sort.Strings(keys)
	return strings.Join(keys, " ")
}

func put(t *testing.T, a *app.App, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if err := a.DraftPut(app.Draft{Key: k, Text: "черновик " + k}); err != nil {
			t.Fatalf("DraftPut %s: %v", k, err)
		}
	}
}

func TestDraftsAreKeptAndForgottenWhenEmpty(t *testing.T) {
	r := newRig(t, app.ModePublic)
	d := app.Draft{Key: "d:ab", Text: "не отправлено", ReplyID: "m1", ReplySender: "cd", ReplyMine: true}
	if err := r.a.DraftPut(d); err != nil {
		t.Fatal(err)
	}
	list, err := r.a.Drafts()
	if err != nil || len(list) != 1 || list[0] != d {
		t.Fatalf("drafts %+v, %v", list, err)
	}
	if err := r.a.DraftPut(app.Draft{Key: "d:ab"}); err != nil {
		t.Fatal(err)
	}
	if got := draftKeys(t, r.a); got != "" {
		t.Fatalf("an empty draft stays: %q", got)
	}
	for _, bad := range []app.Draft{
		{Key: "", Text: "x"}, {Key: "x:ab", Text: "x"}, {Key: "d:" + strings.Repeat("a", 700), Text: "x"},
		{Key: "d:ab", Text: strings.Repeat("a", convlog.MaxTextLen+1)}, {Key: "d:ab", Text: "\xff"},
		{Key: "d:ab", Text: "x", ReplyID: strings.Repeat("a", 300)},
	} {
		if err := r.a.DraftPut(bad); !errors.Is(err, app.ErrBadDraft) {
			t.Fatalf("a bad draft %q: %v", bad.Key, err)
		}
	}
	for i := 0; i < app.MaxDrafts; i++ {
		put(t, r.a, fmt.Sprintf("g:%d", i))
	}
	if err := r.a.DraftPut(app.Draft{Key: "g:more", Text: "x"}); !errors.Is(err, app.ErrDraftsFull) {
		t.Fatalf("beyond the limit: %v", err)
	}
	put(t, r.a, "g:3") // one already kept is still changed
}

func TestDraftsOutliveAReopenOfTheEncryptedStore(t *testing.T) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	t.Cleanup(sk.Destroy)
	dir := t.TempDir()
	open := func() (*app.App, *store.Store) {
		st, err := store.Open(store.Options{Dir: dir, Key: sk, MemCapMB: 64})
		if err != nil {
			t.Fatal(err)
		}
		r := newRig(t, app.ModePublic)
		a, err := app.New(app.Config{Runtime: r.rt, Links: r.ln, Store: st.Store("v2/app"), Clock: clock{}, Self: nid(1), Mode: app.ModePublic, Version: "0.3.0"})
		if err != nil {
			t.Fatal(err)
		}
		return a, st
	}
	a, st := open()
	const secretText = "SECRET-DRAFT-WORDS-0123456789"
	if err := a.DraftPut(app.Draft{Key: "d:ab", Text: secretText}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	// on disk the words are not to be read
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if bytes.Contains(raw, []byte(secretText)) {
			t.Errorf("the draft is readable in %s", filepath.Base(p))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	b, st2 := open()
	defer st2.Close()
	list, err := b.Drafts()
	if err != nil || len(list) != 1 || list[0].Text != secretText {
		t.Fatalf("after a reopen %+v, %v", list, err)
	}
}

func TestADraftIsNeverSentNorSynced(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	send(t, alice, gref(id, ""), "до черновика")
	w.drain()
	history := func(n *gNode) int {
		p, err := n.app.ChatHistory(ctx, gref(id, ""), "", 100)
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Messages)
	}
	letters, mine, theirs := totalLetters(w), history(alice), history(bob)
	put(t, alice.app, "g:"+id, "d:"+bob.nodeHex())
	w.drain()
	if totalLetters(w) != letters || history(alice) != mine || history(bob) != theirs {
		t.Fatalf("a draft went out: letters %d -> %d, history %d -> %d, theirs %d -> %d", letters, totalLetters(w), mine, history(alice), theirs, history(bob))
	}
	if got := draftKeys(t, alice.app); got != "d:"+bob.nodeHex()+" g:"+id {
		t.Fatalf("alice keeps %q", got)
	}
	if got := draftKeys(t, bob.app); got != "" {
		t.Fatalf("bob has %q", got)
	}
}

func TestDraftsGoWithTheChat(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	mine := []string{"g:" + id, "g:" + id + "/ch", "g:" + id + "#root"}
	other := "g:" + id + "x" // another chat whose name only begins the same
	for _, n := range []*gNode{bob, carol} {
		put(t, n.app, append(mine, other)...)
	}
	// one leaves, the other is removed
	if err := bob.app.LeaveGroup(ctx, id); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := draftKeys(t, bob.app); got != other {
		t.Fatalf("after leaving: %q", got)
	}
	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := draftKeys(t, carol.app); got != other {
		t.Fatalf("after being removed: %q", got)
	}

	net, a, b := newChatPair(t)
	a.befriend(t, b)
	put(t, a.app, "d:"+b.nodeHex(), "d:"+b.nodeHex()+"#r", "d:ff")
	if err := a.app.DeleteContact(b.nodeHex()); err != nil {
		t.Fatal(err)
	}
	if got := draftKeys(t, a.app); got != "d:ff" {
		t.Fatalf("after deleting the contact: %q", got)
	}
	// a request that is dismissed
	if _, err := a.app.ChatSend(ctx, dm(b.nodeHex()), app.SendReq{Text: "здравствуйте"}); err == nil {
		net.drain(t)
		put(t, b.app, "d:"+a.nodeHex())
		if err := b.app.DismissRequest(a.nodeHex()); err != nil {
			t.Fatal(err)
		}
		if got := draftKeys(t, b.app); got != "" {
			t.Fatalf("after dismissing the request: %q", got)
		}
	} else {
		t.Logf("no request to dismiss: %v", err)
	}
}
