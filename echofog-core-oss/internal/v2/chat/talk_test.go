package chat

import (
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// Who has letters waiting, and with whom there were letters lately (the order of the calls back
// after a change of the network). Receipts, signals and the wires of other services are no letters.
func TestWaitingAndTalkedCountOnlyLetters(t *testing.T) {
	w := newWorld(t)
	from, letter, wire, silent := w.newPeer(), w.newPeer(), w.newPeer(), w.newPeer()
	for _, p := range []*peer{letter, wire} {
		w.down[p.self.Device] = true
	}
	w.mailDown = true
	w.send(from, letter, "письмо")
	if _, err := from.svc.Send(t.Context(), wire.self.Node, &chatpb.PersonalMessageProto{Metadata: "call:1", Timestamp: 1}); err != nil {
		t.Fatal(err)
	}
	w.tick(from)

	waiting := from.svc.Waiting()
	if !waiting[letter.self.Node] || waiting[wire.self.Node] || waiting[silent.self.Node] || len(waiting) != 1 {
		t.Fatalf("waiting letters for %d accounts: %v", len(waiting), waiting)
	}
	talked := from.svc.Talked()
	if _, ok := talked[letter.self.Node]; !ok || len(talked) != 1 {
		t.Fatalf("talked with %d accounts, want the one written to", len(talked))
	}

	// a letter received counts as talk too, and the memory outlives a restart
	w.clock.Add(2 * time.Hour)
	w.send(silent, from, "и мне")
	w.tick(silent, from)
	if _, ok := from.svc.Talked()[silent.self.Node]; !ok {
		t.Fatal("a letter received is not remembered")
	}
	from.restart()
	talked = from.svc.Talked()
	at, ok := talked[silent.self.Node]
	if !ok || at.Unix() != w.clock.Now().Unix() {
		t.Fatalf("after a restart: %v %v", ok, at)
	}
	if _, ok := talked[letter.self.Node]; !ok {
		t.Fatal("after a restart the earlier talk is gone")
	}
}
