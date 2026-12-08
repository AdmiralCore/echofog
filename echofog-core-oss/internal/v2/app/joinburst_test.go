package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// joinBurst is how many newcomers of one group are answered at once.
const joinBurst = 30

// Fifty newcomers of one link within ten seconds: the history is on its way to every one of them within two minutes.
func TestFiftyNewcomersAreAllAnsweredWithinTwoMinutes(t *testing.T) {
	w, alice, ask := asStrangers(t)
	var asked [][32]byte
	for i := range 50 {
		w.clk.off.Store(int64(time.Duration(i) * 200 * time.Millisecond))
		pub := strangerKey(t)
		asked = append(asked, convsync.NodeOf(pub))
		ask(pub)
	}
	if n := len(w.handedTo(alice)); n < joinBurst {
		t.Fatalf("%d answered at once, want %d", n, joinBurst)
	}
	for at := 10 * time.Second; at <= 2*time.Minute; at += 5 * time.Second {
		w.clk.off.Store(int64(at))
		alice.app.ServeJoinQueue(context.Background())
	}
	if n := len(w.handedTo(alice)); n != len(asked) {
		t.Fatalf("%d of %d answered after two minutes", n, len(asked))
	}
}

// However many ask at once, no more than the burst is answered; then ten a minute; a long quiet gives the burst back and no more.
func TestTheBurstOfJoinAnswersIsBounded(t *testing.T) {
	w, alice, ask := asStrangers(t)
	for range 60 {
		ask(strangerKey(t))
	}
	if n := len(w.handedTo(alice)); n != joinBurst {
		t.Fatalf("%d answered at once, want %d", n, joinBurst)
	}
	w.clk.off.Store(int64(time.Minute))
	alice.app.ServeJoinQueue(context.Background())
	if n := len(w.handedTo(alice)); n != joinBurst+10 {
		t.Fatalf("%d answered after a minute, want %d", n, joinBurst+10)
	}
	w.clk.off.Store(int64(50 * time.Minute)) // what still waited is dropped by now
	alice.app.ServeJoinQueue(context.Background())
	for range 60 {
		ask(strangerKey(t))
	}
	if n := len(w.handedTo(alice)); n != 2*joinBurst+10 {
		t.Fatalf("%d answered after a long quiet, want %d", n, 2*joinBurst+10)
	}
}

// The history is read once for the newcomers that come together, and again when the log has grown.
func TestNewcomersThatComeTogetherShareOneHistory(t *testing.T) {
	w, ns := newGroupWorld(t, 1)
	alice, ctx := ns[0], context.Background()
	g, err := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	id, nonce := g.ID, inv.Nonce
	for range 5 {
		askAs(t, alice, id, nonce, strangerKey(t))
	}
	if n := alice.app.HistoryBuilds(); n != 1 {
		t.Fatalf("%d histories read for five newcomers, want 1", n)
	}
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "news", Name: "news"}); err != nil {
		t.Fatal(err)
	}
	askAs(t, alice, id, nonce, strangerKey(t))
	if n := alice.app.HistoryBuilds(); n != 2 {
		t.Fatalf("%d histories read after the log grew, want 2", n)
	}
}
