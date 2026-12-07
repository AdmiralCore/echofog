package mailbox

import (
	"errors"
	"testing"
)

// A kept queue holds the card of a short link: whoever has the link reads it, only its owner writes
// into it or takes from it.
func TestAKeptQueueIsReadByAnybodyAndChangedByItsOwner(t *testing.T) {
	f := newFixture(t, nil)
	owner, holder := f.peer(1), f.otherPeer(2)
	m := QueueCreate{Req: 1, Queue: f.queue, AuthKey: f.authKey(), TTL: 14, Kept: true}
	parsed, err := ParseQueueCreate(m.Append(nil))
	if err != nil || !parsed.Kept {
		t.Fatalf("on the wire: %v %+v", err, parsed)
	}
	if _, err := f.srv.CreateQueue(owner, parsed); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.deposit(t, owner, []byte("card"), 0); st != StatusStored {
		t.Fatalf("owner deposit: %d", st)
	}
	if st, _ := f.deposit(t, holder, []byte("junk"), 0); st != StatusRefused {
		t.Fatalf("a holder deposits: %d", st)
	}
	items, _ := f.fetch(t, holder, nil, 10, 0)
	if len(items) != 1 || string(items[0].Blob) != "card" {
		t.Fatalf("the holder reads: %v", items)
	}
	ack := func(p Peer) error {
		return f.srv.Ack(p, Ack{Req: 4, Queue: f.queue, IDs: [][]byte{items[0].ID}, Auth: signFor(t, f.signer, OpAck, p.SID, f.queue, 4)})
	}
	if err := ack(holder); !errors.Is(err, ErrAuth) {
		t.Fatalf("a holder takes it: %v", err)
	}
	if left, _ := f.fetch(t, holder, nil, 10, 0); len(left) != 1 {
		t.Fatalf("it is gone: %v", left)
	}
	if err := ack(owner); err != nil {
		t.Fatal(err)
	}
	if left, _ := f.fetch(t, holder, nil, 10, 0); len(left) != 0 {
		t.Fatalf("the owner did not take it: %v", left)
	}
}
