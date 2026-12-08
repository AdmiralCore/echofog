package chat

import (
	"context"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"testing"
	"time"
)

// hangFirst is the mailbox whose first anchor never answers until it is given up, as a forwarding
// relay does that cannot reach an anchor.
type hangFirst struct{ *anchors }

func (h hangFirst) DepositTo(ctx context.Context, t MailTarget, env []byte) error {
	if t.Queue[0] == 1 {
		<-ctx.Done()
		return ctx.Err()
	}
	return h.anchors.DepositTo(ctx, t, env)
}

// TestASilentFirstAnchorDoesNotHoldTheLetter: the second anchor is tried beside the first after
// DepositHedge, and the letter lies in the mailbox without waiting for the first to give up.
func TestASilentFirstAnchorDoesNotHoldTheLetter(t *testing.T) {
	defer func(d time.Duration) { DepositHedge = d }(DepositHedge)
	DepositHedge = 30 * time.Millisecond
	w := newWorld(t)
	m := &anchors{mailFake: mailFake{w: w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
		book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
	h := hangFirst{m}
	w.tune = func(sc *ServiceConfig) { sc.Mail, sc.Addresses, sc.Reach = h, m, m }
	a := w.newPeer()
	w.tune = nil
	b := w.newPeer()
	w.down[b.self.Device] = true

	id := w.send(a, b, "late anchor")
	start := time.Now()
	w.later(a, 0)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the letter waited %v for the silent anchor", took)
	}
	if status(a, id) != StateMailbox || len(m.at(2)) != 1 || len(m.at(1)) != 0 {
		t.Fatalf("state %v, %d in the first queue and %d in the second", status(a, id), len(m.at(1)), len(m.at(2)))
	}
}

// silentRelay is a depositor whose first forwarding relay does not answer until it is given up, as a
// relay that cannot reach the mailbox relay (it refuses only after 15 s).
type silentRelay struct{ *fakeDepositor }

func (s silentRelay) Deposit(ctx context.Context, via [32]byte, t mailbox.Target, blob []byte) (uint32, error) {
	if via == [32]byte{1} {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	return mailbox.StatusStored, nil
}

// TestASilentForwardingRelayDoesNotHoldTheDeposit: the next relay is asked beside the first after
// DepositHedge and takes the letter; the silent one is let go.
func TestASilentForwardingRelayDoesNotHoldTheDeposit(t *testing.T) {
	defer func(d time.Duration) { DepositHedge = d }(DepositHedge)
	DepositHedge = 30 * time.Millisecond
	m, f, d, c := newMail(t)
	m.Sender = silentRelay{f}
	_ = d.Put([32]byte{5}, target(7, c.Now().Add(time.Hour)))
	start := time.Now()
	if err := m.Deposit(context.Background(), [32]byte{5}, []byte("e")); err != nil {
		t.Fatalf("the second relay should take it: %v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("the deposit waited %v for the silent relay", took)
	}
}
