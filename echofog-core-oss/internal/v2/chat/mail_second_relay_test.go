package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

// A forwarding relay that refuses (the next relay did not answer it, or its quota for us is spent)
// leaves one try through another; a second refusal leaves the letter to the usual repeats.
func TestARefusedDepositGoesOnceThroughAnotherRelay(t *testing.T) {
	m, f, d, c := newMail(t)
	m.Via = func() [][32]byte { return [][32]byte{{1}, {2}, {3}} }
	node := [32]byte{5}
	_ = d.Put(node, target(7, c.Now().Add(time.Hour)))

	f.status[[32]byte{1}] = mailbox.StatusRefused
	f.status[[32]byte{2}] = mailbox.StatusStored
	if err := m.Deposit(context.Background(), node, []byte("e")); err != nil || len(f.calls) != 2 || f.calls[1].via != ([32]byte{2}) {
		t.Fatalf("the second relay takes it: %v, calls %d", err, len(f.calls))
	}

	f.calls = nil
	f.status[[32]byte{2}] = mailbox.StatusRefused
	f.status[[32]byte{3}] = mailbox.StatusStored
	if err := m.Deposit(context.Background(), node, []byte("e")); !errors.Is(err, mailbox.ErrRefused) || len(f.calls) != 2 {
		t.Fatalf("two refusals: %v, calls %d", err, len(f.calls))
	}

	f.calls = nil
	m.Via = func() [][32]byte { return [][32]byte{{1}} }
	if err := m.Deposit(context.Background(), node, []byte("e")); !errors.Is(err, mailbox.ErrRefused) || len(f.calls) != 1 {
		t.Fatalf("no other relay: %v, calls %d", err, len(f.calls))
	}
}
