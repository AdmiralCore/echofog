package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

type signAnn struct {
	mu   sync.Mutex
	call string
	key  [32]byte
}

func (s *signAnn) SignAnnounce(callID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if callID != s.call {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(s.key[:])
}

// CALL-SIGN-1: a member's `sk` travels in its own call and alive, the others keep it, and the listener hears of a change.
func TestSignAnnouncementsReachTheOthers(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	var heard []string
	var mu sync.Mutex
	bob.app.SetSignListener(func(callID string) { mu.Lock(); heard = append(heard, callID); mu.Unlock() })
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, ok := bob.app.SignKeyOf(c.CallID, alice.nodeHex()); ok {
		t.Fatal("a key was known before it was announced")
	}
	ann := &signAnn{call: c.CallID, key: key32(7)}
	alice.app.SetSignAnnouncer(ann)
	w.clk.off.Add(int64(time.Minute))
	if err := alice.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	got, ok := bob.app.SignKeyOf(c.CallID, alice.nodeHex())
	if !ok || !bytes.Equal(got, ann.key[:]) {
		t.Fatalf("bob has key %x, %v; want the announced one", got, ok)
	}
	if _, ok := bob.app.SignKeyOf("call_other", alice.nodeHex()); ok {
		t.Fatal("a key of another call")
	}
	mu.Lock()
	n := len(heard)
	mu.Unlock()
	if n == 0 {
		t.Fatal("the listener was not told of the new key")
	}
	// the key changes with the next announcement (a restart of the node)
	ann.mu.Lock()
	ann.key = key32(8)
	ann.mu.Unlock()
	w.clk.off.Add(int64(time.Minute))
	_ = alice.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator)
	w.drain()
	if got, _ := bob.app.SignKeyOf(c.CallID, alice.nodeHex()); !bytes.Equal(got, ann.key[:]) {
		t.Fatalf("bob kept %x after a new announcement", got)
	}
}

// The key is the member's own: a member cannot announce a key for another, since the sender of the message is the one
// whose key is kept.
func TestSignKeyIsKeptForTheSenderOfTheMessageOnly(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	carol.app.SetSignAnnouncer(&signAnn{call: c.CallID, key: key32(9)})
	w.clk.off.Add(int64(time.Minute))
	_ = carol.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator)
	w.drain()
	if got, ok := bob.app.SignKeyOf(c.CallID, carol.nodeHex()); !ok || got[0] != 9 {
		t.Fatalf("carol's own key is missing: %x %v", got, ok)
	}
	if _, ok := bob.app.SignKeyOf(c.CallID, alice.nodeHex()); ok {
		t.Fatal("alice has a key that nobody announced for her")
	}
}

// A member that leaves the call takes its announced key with it.
func TestSignKeyGoesWhenTheMemberLeavesTheRoomCall(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	c, err := alice.app.StartRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	bob.app.SetSignAnnouncer(&signAnn{call: c.CallID, key: key32(5)})
	w.clk.off.Add(int64(time.Minute))
	if err := bob.app.KeepGroupCallAlive(ctx, id, "room", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, ok := alice.app.SignKeyOf(c.CallID, bob.nodeHex()); !ok {
		t.Fatal("the key was not kept")
	}
	if err := bob.app.LeaveRoomCall(ctx, id, "room", c.CallID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, ok := alice.app.SignKeyOf(c.CallID, bob.nodeHex()); ok {
		t.Fatal("a member that left kept its key")
	}
}
