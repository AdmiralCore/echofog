package mailbox

import "testing"

// A mailbox with no room says so and keeps what it holds; what the owner takes frees the room at once.
func TestAFullQueueKeepsWhatItHoldsAndTheAckFreesRoom(t *testing.T) {
	f := newFixture(t, func(c *Config) { c.Limits = &Limits{PrivateItems: 2} })
	p := f.peer(1)
	f.create(t, p, 0, false, 0)
	_, first := f.deposit(t, p, []byte("one"), 0)
	f.deposit(t, p, []byte("two"), 0)
	if st, _ := f.deposit(t, p, []byte("three"), 0); st != StatusFull {
		t.Fatalf("status %d, want full", st)
	}
	if items, _ := f.fetch(t, p, nil, 10, 0); len(items) != 2 {
		t.Fatalf("%d items after the refusal, want the two that were there", len(items))
	}
	if err := f.srv.Ack(p, Ack{Req: 4, Queue: f.queue, IDs: [][]byte{first}, Auth: signFor(t, f.signer, OpAck, p.SID, f.queue, 4)}); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.deposit(t, p, []byte("three"), 0); st != StatusStored {
		t.Fatalf("status %d after the ack", st)
	}
}
