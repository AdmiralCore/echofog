package node_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// sleepingRecipient is a chat node in background=limited mode whose fetch loop has had its first turn
// and now sleeps for minutes, with a queue on M and one message waiting there. deposit leaves another.
func sleepingRecipient(t *testing.T) (w *mailboxWorld, rcpt *testNode, deposit func()) {
	t.Helper()
	w = newMailboxWorld(t)
	rcpt = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.MailboxRelays = func() [][32]byte { return [][32]byte{[32]byte(w.m.id.DeviceID)} }
		c.MailboxWait = time.Second
	})
	if err := rcpt.rt.SetBackground(node.BackgroundLimited); err != nil {
		t.Fatal(err)
	}
	rcpt.start(t)
	node.SetMailboxClientOpts(rcpt.rt, w.dialOpts(t))
	time.Sleep(time.Second) // the first turn of the loop is over: the next one is minutes away
	if err := node.MailboxReceiverTick(rcpt.rt, context.Background()); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	q := node.MailboxQueues(rcpt.rt)
	if len(q) != 1 {
		t.Fatalf("queues %v", q)
	}
	sender := &mailbox.Sender{Dial: w.s.rt.MailboxDialer(w.dialOpts(t))}
	deposit = func() {
		t.Helper()
		// garbage: the chat service finds it final and lets it go, so the queue drains
		st, err := sender.Deposit(context.Background(), [32]byte(w.f.id.DeviceID), w.target(t, q[0].Queue[:]),
			bytes.Repeat([]byte{1}, 200))
		if err != nil || st != mailbox.StatusStored {
			t.Fatalf("deposit: %d %v", st, err)
		}
	}
	deposit()
	return w, rcpt, deposit
}

func drained(w *mailboxWorld, within time.Duration) bool {
	for end := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if node.MailboxItems(w.m.rt) == 0 {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// The phone comes to the foreground: the message must not wait for the pause of the limited mode.
func TestMailboxLoopWakesOnTheReturnToForeground(t *testing.T) {
	w, rcpt, _ := sleepingRecipient(t)
	if drained(w, 2*time.Second) {
		t.Fatal("the sleeping loop fetched by itself: the test proves nothing")
	}
	if err := rcpt.rt.SetBackground(node.BackgroundForeground); err != nil {
		t.Fatal(err)
	}
	if !drained(w, 10*time.Second) {
		t.Fatal("the message was not fetched after the return to the foreground")
	}
}

// WakeMailbox is for what the state does not show: the network changed and the relay must be dialed again.
func TestWakeMailboxFetchesAtOnce(t *testing.T) {
	w, rcpt, _ := sleepingRecipient(t)
	rcpt.rt.WakeMailbox()
	if !drained(w, 10*time.Second) {
		t.Fatal("WakeMailbox did not make the loop fetch")
	}
}

// FetchMailbox is one fetch that the caller can wait for: a scheduled job needs to know when it is over.
func TestFetchMailboxFetchesAndReturns(t *testing.T) {
	w, rcpt, deposit := sleepingRecipient(t)
	for round := 0; round < 2; round++ {
		if round > 0 {
			deposit()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := rcpt.rt.FetchMailbox(ctx)
		cancel()
		if err != nil {
			t.Fatalf("FetchMailbox: %v", err)
		}
		if !drained(w, 10*time.Second) {
			t.Fatalf("round %d: the message is still on the relay", round)
		}
	}
}

func TestFetchMailboxRefusesWhenSuspendedOrStopped(t *testing.T) {
	_, rcpt, _ := sleepingRecipient(t)
	if err := rcpt.rt.SetBackground(node.BackgroundSuspended); err != nil {
		t.Fatal(err)
	}
	if err := rcpt.rt.FetchMailbox(context.Background()); !errors.Is(err, node.ErrBackground) {
		t.Fatalf("suspended: %v, want ErrBackground", err)
	}
	idle := newTestNodeWith(t, cards.Hidden, false, nil, nil, nil)
	if err := idle.rt.FetchMailbox(context.Background()); !errors.Is(err, node.ErrClosed) {
		t.Fatalf("not started: %v, want ErrClosed", err)
	}
	idle.start(t)
	if err := idle.rt.FetchMailbox(context.Background()); err != nil {
		t.Fatalf("a node without a mailbox: %v", err)
	}
}

// FetchMailbox does the work itself: it does not just ask the loop to, which would hide a failure.
func TestFetchMailboxReportsWhatStoppedIt(t *testing.T) {
	_, rcpt, _ := sleepingRecipient(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rcpt.rt.FetchMailbox(ctx); err == nil {
		t.Fatal("a fetch with a cancelled context reported nothing")
	}
}

func TestMailboxLoopWakesFromSuspended(t *testing.T) {
	w, rcpt, deposit := sleepingRecipient(t)
	if err := rcpt.rt.SetBackground(node.BackgroundSuspended); err != nil {
		t.Fatal(err)
	}
	if !drained(w, 10*time.Second) {
		t.Fatal("the message left from before was not fetched on the change")
	}
	deposit()
	time.Sleep(2 * time.Second)
	if drained(w, 0) {
		t.Fatal("a suspended node fetched")
	}
	if err := rcpt.rt.SetBackground(node.BackgroundForeground); err != nil {
		t.Fatal(err)
	}
	if !drained(w, 10*time.Second) {
		t.Fatal("not fetched after the suspension ended")
	}
}
