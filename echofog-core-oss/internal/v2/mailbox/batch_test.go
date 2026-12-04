package mailbox

import (
	"context"
	"slices"
	"testing"
	"time"
)

// The letters of one answer of an anchor are handed over together, and each is acknowledged by its own
// answer.
func TestTheLettersOfOneAnswerAreHandledTogether(t *testing.T) {
	w := newWorld(t)
	r, _ := w.receiver(t, nil, nil)
	var batches [][]string
	r.cfg.HandleBatch = func(_ context.Context, blobs [][]byte, _ []uint64) []bool {
		var got []string
		ack := make([]bool, len(blobs))
		for i, b := range blobs {
			got = append(got, string(b))
			ack[i] = string(b) != "later"
		}
		slices.Sort(got)
		batches = append(batches, got)
		return ack
	}
	if err := r.Open(Slot{Role: RoleSpace, Name: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.deposit(t, r.Queues()[0], "text")
	w.deposit(t, r.Queues()[0], "later")
	w.deposit(t, r.Current(RoleSpace, "s")[0], "ring")
	for range 2 {
		if err := r.Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	want := [][]string{{"later", "ring", "text"}, {"later"}}
	if !slices.EqualFunc(batches, want, slices.Equal) {
		t.Fatalf("batches %q, want %q", batches, want)
	}
}

// The handler is told when each letter lay down on the relay, by the clock of the relay, however
// much later it is fetched: a call is rung or missed by it.
func TestTheHandlerIsToldWhenALetterLayDownOnTheRelay(t *testing.T) {
	w := newWorld(t)
	r, _ := w.receiver(t, nil, nil)
	var got []uint64
	r.cfg.HandleBatch = func(_ context.Context, blobs [][]byte, stored []uint64) []bool {
		got = append(got, stored...)
		return []bool{true}
	}
	if err := r.Open(Slot{Role: RoleSpace, Name: "s"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	laid := uint64(w.clock.Now().Unix())
	w.deposit(t, r.Queues()[0], "ring")
	w.clock.Advance(70 * time.Second)
	if err := r.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []uint64{laid}) {
		t.Fatalf("stored %v, laid down at %d", got, laid)
	}
}
