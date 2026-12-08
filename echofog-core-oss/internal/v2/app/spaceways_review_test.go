package app_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// spaceTeam is a team of nodes without a listener; fakes are their runtimes in the order of ns.
// spaceJoinHost is the join page of the nodes spaceTeam builds ("": none).
var spaceJoinHost string

func spaceTeam(t *testing.T, n int) (*gWorld, []*gNode, string, []*spaceFake) {
	t.Helper()
	var fakes []*spaceFake
	groupWorldConfig = func(c *app.Config) {
		f := &spaceFake{fakeRuntime: c.Runtime.(*fakeRuntime), self: c.Self}
		fakes = append(fakes, f)
		c.Runtime = f
		c.JoinHost = spaceJoinHost
	}
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, id := team(t, n)
	return w, ns, id, fakes
}

func spacePass(w *gWorld, ns []*gNode) {
	for i := 0; i < 2; i++ {
		for _, n := range ns {
			n.app.RefreshSpacesForTest(context.Background())
		}
		w.drain()
	}
}

// restart is the app of the node started again over what it keeps, with a new runtime.
func (g *gNode) restart(t *testing.T) (*app.App, *spaceFake) {
	t.Helper()
	w := g.world
	sign := func(b []byte) ([]byte, error) { return ed25519.Sign(g.priv, b), nil }
	book, err := app.NewGroupBook(app.BookConfig{Pub: g.pub, Sign: sign, Store: g.bookStore, Clock: w.clk})
	if err != nil {
		t.Fatal(err)
	}
	rg := newRig(t, app.ModePublic)
	f := &spaceFake{fakeRuntime: rg.rt, self: g.node}
	a, err := app.New(app.Config{Runtime: f, Links: rg.ln, Store: g.rig.kv, Clock: w.clk, Self: g.node, Mode: app.ModePublic,
		Convs: g.eng, Groups: book, Prefs: g.prefs, PubOf: func(ctx context.Context, n [32]byte) ([32]byte, error) { return w.Pub(ctx, n) }})
	if err != nil {
		t.Fatal(err)
	}
	return a, f
}

// A removal that makes the log compute its views again (it arrives behind events already applied)
// still ends the sessions of the removed member and rotates the pass (review F1, T11).
func TestReachRemovalThatRebuildsTheLogStillCounts(t *testing.T) {
	w, ns, id, fakes := spaceTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	spacePass(w, ns)

	var held []gLetter
	w.drop = func(l gLetter) bool {
		if l.to == bob.node {
			held = append(held, l)
			return true
		}
		return false
	}
	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	// bob writes meanwhile: his clock runs past the removal
	for i := 0; i < 5; i++ {
		if _, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "пока не знаю"}); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	w.drop = nil
	w.mu.Lock()
	w.queue = append(w.queue, held...)
	w.mu.Unlock()
	w.drain()
	if bob.app.Member(id, carol.node) {
		t.Fatal("the stand is wrong: bob did not take the removal")
	}
	spacePass(w, []*gNode{alice, bob})
	rotations, closed := fakes[1].counts()
	if closed == 0 || rotations == 0 {
		t.Fatalf("after a removal that rebuilt the log: %d sessions closed, %d rotations", closed, rotations)
	}
}

// A rotation that waits (a second removal soon after the first) is kept over a restart (review F3).
func TestReachWaitingRotationSurvivesARestart(t *testing.T) {
	w, ns, id, fakes := spaceTeam(t, 4)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	spacePass(w, ns)
	for _, gone := range ns[2:] {
		if err := alice.app.GroupRemove(ctx, id, gone.nodeHex(), false); err != nil {
			t.Fatal(err)
		}
		w.drain()
		spacePass(w, ns[:2])
	}
	if rotations, _ := fakes[1].counts(); rotations != 1 {
		t.Fatalf("%d rotations: the second one waits", rotations)
	}
	again, fresh := bob.restart(t)
	w.clk.off.Add(int64(11 * time.Minute))
	again.RefreshSpacesForTest(ctx)
	if rotations, _ := fresh.counts(); rotations != 1 {
		t.Fatalf("the waiting rotation was lost over a restart: %d on the new runtime", rotations)
	}
}

// The way a link carries ends with its invitation, whoever revoked it (review F5).
func TestReachLinkWayEndsWithItsInvitation(t *testing.T) {
	w, ns, id, fakes := spaceTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	inv, err := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if !strings.HasPrefix(inv.Link, "echofog-group:3:") {
		t.Fatalf("a node without a listener writes %.20s", inv.Link)
	}
	spacePass(w, ns)
	if fakes[1].linkRevoked() != 0 {
		t.Fatal("a live invitation lost its way")
	}
	if err := alice.app.GroupInviteRevoke(ctx, id, inv.Nonce); err != nil {
		t.Fatal(err)
	}
	w.drain()
	spacePass(w, ns)
	if fakes[1].linkRevoked() != 1 {
		t.Fatalf("the way of a link another member revoked stays: %d revoked", fakes[1].linkRevoked())
	}
}

// A group file may have no password: its invitation carries no way to anybody (review F6, T14).
func TestReachGroupFileCarriesNoWay(t *testing.T) {
	_, ns, id, _ := spaceTeam(t, 2)
	path := filepath.Join(t.TempDir(), "g.fogzip")
	if err := ns[0].app.GroupSnapshotExport(context.Background(), id, path, ""); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	link, err := ns[0].app.SnapshotLinkForTest(raw, id)
	if err != nil {
		t.Fatal(err)
	}
	if way, d, err := ns[0].app.ParseInviteForTest(link); err != nil || way || d != 0 {
		t.Fatalf("the link in a group file: way %v, d %d, %v", way, d, err)
	}
}

// An invitation whose link cannot be made leaves nothing behind: without an entry node no
// invitation piles up in the log until no more can be made (review B2).
func TestReachInvitationWithoutAWayLeavesNothing(t *testing.T) {
	w, ns, id, fakes := spaceTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	spacePass(w, ns)
	count := func(n *gNode) int {
		list, err := n.app.GroupInvites(id)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	before, seen := count(alice), count(bob)

	noEntry := errors.New("no entry node")
	fakes[0].setLinkErr(noEntry)
	for i := 0; i < app.MaxActiveInvites+5; i++ {
		if _, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour}); !errors.Is(err, noEntry) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	w.drain()
	if here, there := count(alice)-before, count(bob)-seen; here != 0 || there != 0 {
		t.Fatalf("failed attempts left %d invitations here and %d at the other member", here, there)
	}

	fakes[0].setLinkErr(nil)
	inv, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	if err != nil || !strings.HasPrefix(inv.Link, "echofog-group:3:") {
		t.Fatalf("with an entry node again: %.20s %v", inv.Link, err)
	}
	// an invitation the log refuses takes its way back
	revoked := fakes[0].linkRevoked()
	if _, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Label: strings.Repeat("я", 5000)}); !errors.Is(err, app.ErrRequest) {
		t.Fatalf("a note too long: %v", err)
	}
	if got := fakes[0].linkRevoked(); got != revoked+1 {
		t.Fatalf("the way of a refused invitation stays: %d revoked, want %d", got, revoked+1)
	}
}

// Who is removed from a space loses the pass its link gave as well (T11).
func TestReachRemovedMemberLosesThePassOfTheLink(t *testing.T) {
	w, ns, id, fakes := spaceTeam(t, 3)
	alice, carol := ns[0], ns[2]
	spacePass(w, ns)
	if err := alice.app.GroupRemove(context.Background(), id, carol.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	spacePass(w, ns[:2])
	for i := range ns[:2] {
		fakes[i].mu.Lock()
		forgot := append([][32]byte(nil), fakes[i].forgot...)
		fakes[i].mu.Unlock()
		if len(forgot) != 1 || forgot[0] != carol.node {
			t.Fatalf("member %d forgot %d newcomers", i, len(forgot))
		}
	}
}
