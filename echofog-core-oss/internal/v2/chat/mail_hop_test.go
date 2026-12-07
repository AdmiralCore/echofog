package chat

import (
	"context"
	"errors"
	"fmt"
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

// Forwarders that refuse are no reason to hand the letter to the recipient's relay at once: it would
// learn who writes, and it can make them refuse by not taking what they forward. While a relay was not
// asked, it is asked next; when all have failed, the letter waits for SingleHopAfter, and only then a
// later attempt hands it to the recipient's relay.
func TestRefusedByTheOthersTheLetterWaitsBeforeASingleHop(t *testing.T) {
	d := &hopDepositor{status: map[[32]byte]uint32{{'A'}: mailbox.StatusRefused, {'B'}: mailbox.StatusRefused,
		{'C'}: mailbox.StatusRefused}}
	single, now := 0, time.Now()
	m := &MailboxMail{
		Sender:    d,
		Via:       func() [][32]byte { return [][32]byte{{'M'}, {'A'}, {'B'}, {'C'}} },
		HS:        func([32]byte, []byte) ([]byte, error) { return make([]byte, 32), nil },
		Now:       func() time.Time { return now },
		SingleHop: func([32]byte) { single++ },
	}
	to := MailTarget{Relay: [32]byte{'M'}, NotAfter: now.Add(time.Hour)}
	held := func(want ...[32]byte) {
		t.Helper()
		d.asked = nil
		err := m.DepositTo(context.Background(), to, []byte("x"))
		if !errors.Is(err, ErrSingleHopHeld) || !errors.Is(err, mailbox.ErrRefused) {
			t.Fatalf("%v", err)
		}
		if !slices.Equal(d.asked, want) || single != 0 {
			t.Fatalf("asked %v, want %v; single hops %d", d.asked, want, single)
		}
	}
	held([32]byte{'A'}, [32]byte{'B'})
	held([32]byte{'C'}, [32]byte{'A'}) // the one not asked yet is first
	for range 9 {
		now = now.Add(time.Minute)
		d.asked = nil
		if err := m.DepositTo(context.Background(), to, []byte("x")); !errors.Is(err, ErrSingleHopHeld) {
			t.Fatalf("%v", err)
		}
	}
	now = now.Add(time.Minute - time.Second)
	held([32]byte{'A'}, [32]byte{'B'})
	now = now.Add(time.Second)
	d.asked = nil
	if err := m.DepositTo(context.Background(), to, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.asked, [][32]byte{{'M'}}) || single != 1 {
		t.Fatalf("asked %v, single hops %d", d.asked, single)
	}
}

// The ten minutes are ten minutes of retries: a hold that nothing was tried for starts over, so that a
// letter hours later is not handed to the recipient's relay at once.
func TestAHoldNothingWasRetriedForStartsOver(t *testing.T) {
	d := &hopDepositor{status: map[[32]byte]uint32{{'A'}: mailbox.StatusRefused, {'B'}: mailbox.StatusRefused}}
	now := time.Now()
	m := &MailboxMail{
		Sender: d,
		Via:    func() [][32]byte { return [][32]byte{{'M'}, {'A'}, {'B'}} },
		HS:     func([32]byte, []byte) ([]byte, error) { return make([]byte, 32), nil },
		Now:    func() time.Time { return now },
	}
	to := MailTarget{Relay: [32]byte{'M'}, NotAfter: now.Add(24 * time.Hour)}
	if err := m.DepositTo(context.Background(), to, []byte("x")); !errors.Is(err, ErrSingleHopHeld) {
		t.Fatalf("%v", err)
	}
	now = now.Add(6 * time.Hour)
	d.status, d.asked = nil, nil
	if err := m.DepositTo(context.Background(), to, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(d.asked, [][32]byte{{'A'}}) {
		t.Fatalf("asked %v", d.asked)
	}
}

// A held letter is named by its own reason, not as refused by the mailbox.
func TestAHeldLetterIsNamedSingleHopMail(t *testing.T) {
	err := fmt.Errorf("%w: %w", ErrSingleHopHeld, mailbox.ErrRefused)
	if c := ErrorClass(err); c != "single-hop-mail" || depositCauses[c] == "" {
		t.Fatalf("class %q, cause %q", c, depositCauses[c])
	}
}

// The ten minutes are of one letter, and start over when a relay not seen before appears.
func TestTheWaitIsPerLetterAndStartsOverForANewForwarder(t *testing.T) {
	d := &hopDepositor{status: map[[32]byte]uint32{{'A'}: mailbox.StatusRefused, {'C'}: mailbox.StatusRefused}}
	now, via := time.Now(), [][32]byte{{'M'}, {'A'}}
	m := &MailboxMail{
		Sender: d,
		Via:    func() [][32]byte { return via },
		HS:     func([32]byte, []byte) ([]byte, error) { return make([]byte, 32), nil },
		Now:    func() time.Time { return now },
	}
	to := MailTarget{Relay: [32]byte{'M'}, NotAfter: now.Add(24 * time.Hour)}
	askedM := func(letter string) bool {
		d.asked = nil
		_ = m.DepositTo(context.Background(), to, []byte(letter))
		return slices.Contains(d.asked, [32]byte{'M'})
	}
	minutes := func(n int, letter string) {
		t.Helper()
		for range n {
			if askedM(letter) {
				t.Fatal("the relay of the queue was asked too soon")
			}
			now = now.Add(time.Minute)
		}
	}
	minutes(10, "x")
	if askedM("y") {
		t.Fatal("one letter's wait handed another to the relay of the queue")
	}
	via = append(via, [32]byte{'C'})
	minutes(10, "x") // a new forwarder: the wait starts over
	if !askedM("x") {
		t.Fatal("after ten minutes of retries the relay of the queue is not asked")
	}
}
