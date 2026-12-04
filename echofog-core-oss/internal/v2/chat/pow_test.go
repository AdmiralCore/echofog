package chat

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

type powDepositor struct{ calls []mailbox.Target }

func (d *powDepositor) Deposit(_ context.Context, _ [32]byte, t mailbox.Target, _ []byte) (uint32, error) {
	d.calls = append(d.calls, t)
	if !t.Public {
		return mailbox.StatusPowRequired, nil
	}
	return mailbox.StatusStored, nil
}

// A public queue (that of a contact link) takes a deposit with proof of work only.
func TestAPublicQueueIsDepositedWithProofOfWork(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	f := &powDepositor{}
	m := &MailboxMail{Sender: f, Dir: NewMemMailDirectory(), Now: c.Now,
		Via: func() [][32]byte { return [][32]byte{{1}} },
		HS:  func([32]byte, []byte) ([]byte, error) { return make([]byte, 32), nil }}
	if err := m.DepositTo(context.Background(), target(7, c.Now().Add(time.Hour)), []byte("envelope")); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 || f.calls[1].PowBits != mailbox.DefaultPowBits {
		t.Fatalf("%+v", f.calls)
	}
}
