package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"testing"
	"time"
)

// announcer is a node's whisper as the app sees it: the key it announces for the call it is in.
type announcer struct {
	call string
	key  [32]byte
}

func (a *announcer) WhisperAnnounce(callID string) (int, string) {
	if callID != a.call {
		return 0, ""
	}
	return 1, base64.RawURLEncoding.EncodeToString(a.key[:])
}

func key32(b byte) [32]byte {
	var k [32]byte
	for i := range k {
		k[i] = b
	}
	return k
}

// vwhisper.md §4: a member's `wv` and `wk` travel in its call and alive messages, and the others keep the key.
func TestWhisperAnnouncementsReachTheOthers(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	// nothing announced before the node has a key for the call
	w.drain()
	if _, ok := bob.app.WhisperKeyOf(c.CallID, alice.nodeHex()); ok {
		t.Fatal("a key was known before it was announced")
	}
	ann := &announcer{call: c.CallID, key: key32(7)}
	alice.app.SetWhisperAnnouncer(ann)
	w.clk.off.Add(int64(time.Minute)) // past the keep-alive spacing
	if err := alice.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	got, ok := bob.app.WhisperKeyOf(c.CallID, alice.nodeHex())
	if !ok || !bytes.Equal(got, ann.key[:]) {
		t.Fatalf("bob has key %x, %v; want the announced one", got, ok)
	}
	// a call that is not this one has no key
	if _, ok := bob.app.WhisperKeyOf("call_other", alice.nodeHex()); ok {
		t.Fatal("a key of another call")
	}
	// the key changes with the next announcement (a restart of the node)
	ann.key = key32(8)
	w.clk.off.Add(int64(time.Minute))
	_ = alice.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator)
	w.drain()
	if got, _ := bob.app.WhisperKeyOf(c.CallID, alice.nodeHex()); !bytes.Equal(got, ann.key[:]) {
		t.Fatalf("bob kept %x after a new announcement", got)
	}
}

// vwhisper.md §8 step 2 and §10: who may whisper to this node, by the app's state.
func TestWhisperAdmitJudgesTheSenderByTheCallsState(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, err := alice.app.StartGroupCall(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	now := w.clk.Now()
	// bob and carol join the call: they announce themselves
	for _, n := range []*gNode{bob, carol} {
		n.app.SetWhisperAnnouncer(&announcer{call: c.CallID, key: key32(3)})
	}
	w.clk.off.Add(int64(time.Minute))
	_ = bob.app.KeepGroupCallAlive(ctx, id, "", c.CallID, c.Coordinator)
	w.drain()
	now = w.clk.Now()

	// carol never announced herself in the call: she is not a member of it
	if alice.app.WhisperAdmit(c.CallID, carol.nodeHex(), now.Add(-time.Hour)) {
		t.Fatal("a member that did not announce itself in the call was admitted")
	}
	// bob announced: admitted once the node has heard the room's state or been in the call for 50 s
	if alice.app.WhisperAdmit(c.CallID, bob.nodeHex(), now) {
		// bob is an ordinary member and alice has heard no moderator: the 50 s rule applies
		t.Fatal("whisper was admitted at once for a node that had heard nothing of the room's state")
	}
	if !alice.app.WhisperAdmit(c.CallID, bob.nodeHex(), now.Add(-51*time.Second)) {
		t.Fatal("a member that announced itself was refused after 50 s in the call")
	}
	// another call's id, and a node id that is no node
	if alice.app.WhisperAdmit("call_other", bob.nodeHex(), now.Add(-time.Hour)) || alice.app.WhisperAdmit(c.CallID, "zz", now.Add(-time.Hour)) {
		t.Fatal("an unknown call or a bad node id was admitted")
	}
	// the switch: a moderator turns whisper off for the room
	if !alice.app.WhisperSwitchOn(c.CallID) {
		t.Fatal("whisper is off before anyone set it")
	}
}
