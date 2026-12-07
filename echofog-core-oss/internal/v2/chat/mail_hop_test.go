package chat

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

type hopDepositor struct {
	mu     sync.Mutex
	asked  [][32]byte
	status map[[32]byte]uint32 // the answer of each relay; absent: stored
}

func (d *hopDepositor) Deposit(_ context.Context, via [32]byte, _ mailbox.Target, _ []byte) (uint32, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, via)
	return d.status[via], nil
}

func hop(t *testing.T, d *hopDepositor, via ...[32]byte) (asked, single [][32]byte) {
	t.Helper()
	m := &MailboxMail{
		Sender:    d,
		Via:       func() [][32]byte { return via },
		HS:        func([32]byte, []byte) ([]byte, error) { return make([]byte, 32), nil },
		Now:       time.Now,
		SingleHop: func(m [32]byte) { single = append(single, m) },
	}
	err := m.DepositTo(context.Background(), MailTarget{Relay: [32]byte{'M'}, NotAfter: time.Now().Add(time.Hour)}, []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	return d.asked, single
}

// The recipient's relay is not asked to forward while another relay is at hand.
func TestTheRecipientsRelayDoesNotForwardWhenThereIsAnother(t *testing.T) {
	asked, single := hop(t, &hopDepositor{}, [32]byte{'M'}, [32]byte{'F'})
	if !slices.Equal(asked, [][32]byte{{'F'}}) || len(single) != 0 {
		t.Fatalf("asked %v, single hops %d", asked, len(single))
	}
}

// With no other relay the letter goes to the recipient's relay itself, and that is told.
func TestTheOnlyRelayTakesTheLetterAndItIsTold(t *testing.T) {
	asked, single := hop(t, &hopDepositor{}, [32]byte{'M'})
	if !slices.Equal(asked, [][32]byte{{'M'}}) || !slices.Equal(single, [][32]byte{{'M'}}) {
		t.Fatalf("asked %v, single hops %v", asked, single)
	}
}

// A letter is not held back by forwarders that refuse it: the recipient's relay takes it at last.
func TestTheRecipientsRelayTakesWhatTheOthersRefused(t *testing.T) {
	d := &hopDepositor{status: map[[32]byte]uint32{{'F'}: mailbox.StatusRefused}}
	asked, single := hop(t, d, [32]byte{'M'}, [32]byte{'F'})
	if !slices.Equal(asked, [][32]byte{{'F'}, {'M'}}) || len(single) != 1 {
		t.Fatalf("asked %v, single hops %v", asked, single)
	}
}
