package node_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/soaktest"
)

// A day of the node, compressed: what it does in an hour is done 24 times over, with the carrier clock
// moved on by the hour each time, and what the process holds at the end is what it held after the
// first hours. Run by name: go test -run LeakSoak.
func TestLeakSoak(t *testing.T) {
	soaktest.Only(t)
	raw := &fakeRaw{now: time.Now()}
	clock := func(c *node.Config) { c.CarrierClock = fakeCarrierClock{raw: raw} }
	advance := func(d time.Duration) {
		raw.mu.Lock()
		raw.now = raw.now.Add(d)
		raw.mu.Unlock()
	}

	call := newRelayedCall(t, clock, func(c *node.Config) { asBuilt(c); clock(c) }, func(c *node.Config) { asBuilt(c); clock(c) })
	mail := newMailboxWorld(t)
	receiver := newClientReceiver(t, mail, new([][]byte), &call.mu)
	if err := receiver.Tick(context.Background()); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	queue := receiver.Queues()[0]
	sender := &mailbox.Sender{Dial: mail.s.rt.MailboxDialer(mail.dialOpts(t))}

	stored, talked, reconnected := 0, 0, 0
	line := call.calleeLine
	hour := func(h int) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		// every five minutes the callee loses its line to the relay and comes back
		for i := range 12 {
			advance(5 * time.Minute)
			if i%4 == 0 {
				_ = line.Server.Close() // the relay is gone for it, and the circuits with it
			}
			if _, old, err := call.callee.rt.Session(ctx, call.relay.id.DeviceID, node.DialOpt{}); err == nil {
				_ = old.Close()
			}
			line = call.callee.joinPair(t, call.relay)
			reconnected++
		}
		// two calls of the hour
		for range 2 {
			card, secret := call.card, call.linkSecret
			_, s, err := call.caller.rt.Session(ctx, call.callee.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true})
			if err != nil {
				t.Logf("hour %d: call: %v", h, err)
				continue
			}
			before := call.count()
			stop := make(chan struct{})
			go call.talk(stop)
			for i := 0; i < 100 && call.count() <= before+5; i++ {
				time.Sleep(20 * time.Millisecond)
			}
			close(stop)
			if call.count() > before {
				talked++
			}
			_ = call.caller.rt.NetworkChanged(ctx, node.DialOpt{}) // the path moves under a live session
			_ = s.Close()
		}
		// 42 letters through the forwarding node to the anchor, fetched and acknowledged
		for i := range 42 {
			st, err := sender.Deposit(ctx, [32]byte(mail.f.id.DeviceID), mail.target(t, queue.Queue[:]), []byte(fmt.Sprint("letter ", h, " ", i)))
			if err == nil && st == mailbox.StatusStored {
				stored++
			}
			if i%14 == 13 {
				if err := receiver.Tick(ctx); err != nil {
					t.Logf("hour %d: fetch: %v", h, err)
				}
			}
		}
		call.mu.Lock()
		call.arrived = call.arrived[:0] // the test's own record is not what is weighed
		call.mu.Unlock()
		// the cards are renewed
		_ = call.caller.rt.IngestPeerCard(call.relay.peerCard(t).Env.Raw)
		_ = mail.s.rt.IngestPeerCard(mail.f.peerCard(t).Env.Raw)
	}

	soaktest.Day(t, hour)
	t.Logf("done: %d reconnects, %d calls with media, %d letters stored", reconnected, talked, stored)
	if stored < 42*soaktest.Hours*9/10 || talked < 2*soaktest.Hours*9/10 {
		t.Fatalf("the day did not happen: %d letters, %d calls", stored, talked)
	}
}
