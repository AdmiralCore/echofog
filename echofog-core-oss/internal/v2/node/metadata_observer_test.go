package node_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// What the operator of a mailbox relay can write down (METADATA-WHO-TALKS). These tests record the
// present state; they are not a promise. A change that hides one of these facts turns its check red,
// and the check is then turned around.

type relayNotes struct {
	mu sync.Mutex
	by map[[32]byte]map[[32]byte]bool // account → its devices seen
}

func watch(n *testNode) *relayNotes {
	notes := &relayNotes{by: map[[32]byte]map[[32]byte]bool{}}
	node.ObserveMailboxForTest(n.rt, func(account, device [32]byte) {
		notes.mu.Lock()
		defer notes.mu.Unlock()
		if notes.by[account] == nil {
			notes.by[account] = map[[32]byte]bool{}
		}
		notes.by[account][device] = true
	})
	return notes
}

func (n *relayNotes) devices(account [32]byte) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.by[account])
}

// recipients reads the disk of a relay: whom the letters that lie there are for.
func recipients(t *testing.T, relay *testNode) map[[32]byte]int {
	t.Helper()
	all, err := relay.store.Store(node.MailboxNamespace).Scan([]byte{}, 1000)
	if err != nil {
		t.Fatal(err)
	}
	out := map[[32]byte]int{}
	for _, e := range all {
		if len(e.Value) <= 9 { // an item is version(1) ‖ time(8) ‖ blob
			continue
		}
		if env, err := chatpb.ParseSealedEnvelope(e.Value[9:]); err == nil && len(env.GetTo()) == 32 {
			out[[32]byte(env.GetTo())]++
		}
	}
	return out
}

// observedTalk is the scenario: A writes B twenty letters from one device and one from a second, with
// the relays of via at hand, into a queue of B on M.
func observedTalk(t *testing.T, via func(w *mailboxWorld) [][32]byte) (w *mailboxWorld, atF, atM *relayNotes, a, b *testNode) {
	t.Helper()
	w = newMailboxWorld(t)
	atF, atM = watch(w.f), watch(w.m)

	seeds, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	other, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	other.Account = seeds.Account
	oldIdentity, oldSeq := newIdentity, listSeq
	device := func(s identity.ThrowawaySeeds, seq uint64) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = seq
		n := newTestNode(t, cards.Hidden, false, nil, nil)
		n.start(t)
		return n
	}
	a1, a2 := device(seeds, 1), device(other, 2)
	newIdentity, listSeq = oldIdentity, oldSeq
	b = w.r

	var (
		got [][]byte
		mu  sync.Mutex
	)
	box := newClientReceiver(t, w, &got, &mu)
	if err := box.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	q := box.Queues()[0]
	card := w.m.publicCard(t)
	target := chat.MailTarget{Relay: [32]byte(w.m.id.DeviceID), Queue: q.Queue, NotAfter: q.Expires, RelayCard: card.Env.Raw}
	var ik [32]byte
	if _, err := rand.Read(ik[:]); err != nil {
		t.Fatal(err)
	}
	send := func(from *testNode, letters int) {
		mail := &chat.MailboxMail{
			Sender: &mailbox.Sender{Dial: from.rt.MailboxDialer(w.dialOpts(t))},
			Via:    func() [][32]byte { return via(w) },
			HS:     func([32]byte, []byte) ([]byte, error) { return card.HsKey.Key(), nil },
			Now:    time.Now,
		}
		for range letters {
			env, err := chatcrypto.SealEnvelope([32]byte(b.id.NodeID), ik, aSealKEM(t), bytes.Repeat([]byte{1}, 300))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err = mail.DepositTo(ctx, target, env)
			cancel()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	send(a1, 20)
	send(a2, 1)
	return w, atF, atM, a1, b
}

// Two hops: M names B and not A; F names A with both devices and keeps no letter.
func TestObserverOfTwoHopsKnowsOneEndEach(t *testing.T) {
	w, atF, atM, a, b := observedTalk(t, func(w *mailboxWorld) [][32]byte { return [][32]byte{[32]byte(w.f.id.DeviceID)} })
	if n := recipients(t, w.m)[[32]byte(b.id.NodeID)]; n != 21 {
		t.Fatalf("M reads the recipient on %d letters, want 21", n)
	}
	if n := atM.devices([32]byte(a.id.NodeID)); n != 0 {
		t.Fatalf("M saw %d devices of the sender, want none", n)
	}
	if n := atF.devices([32]byte(a.id.NodeID)); n != 2 {
		t.Fatalf("F links %d devices to the sender's account, want 2", n)
	}
	if n := len(recipients(t, w.f)); n != 0 {
		t.Fatalf("F reads %d recipients", n)
	}
}

// A and B keep mail on the same relay M: M is not the one that forwards while another is at hand.
func TestObserverOfASharedAnchorDoesNotNameTheSender(t *testing.T) {
	w, atF, atM, a, b := observedTalk(t, func(w *mailboxWorld) [][32]byte {
		return [][32]byte{[32]byte(w.m.id.DeviceID), [32]byte(w.f.id.DeviceID)}
	})
	if n := recipients(t, w.m)[[32]byte(b.id.NodeID)]; n != 21 {
		t.Fatalf("M reads the recipient on %d letters, want 21", n)
	}
	if n := atM.devices([32]byte(a.id.NodeID)); n != 0 {
		t.Fatalf("M saw %d devices of the sender, want none", n)
	}
	if n := atF.devices([32]byte(a.id.NodeID)); n != 2 {
		t.Fatalf("F links %d devices to the sender's account, want 2", n)
	}
}

// With no other relay the letter is not held back: it goes to M itself, which then names both ends.
func TestObserverOfTheOnlyRelayNamesBothEnds(t *testing.T) {
	w, _, atM, a, b := observedTalk(t, func(w *mailboxWorld) [][32]byte { return [][32]byte{[32]byte(w.m.id.DeviceID)} })
	if n := recipients(t, w.m)[[32]byte(b.id.NodeID)]; n != 21 {
		t.Fatalf("M reads the recipient on %d letters, want 21", n)
	}
	if n := atM.devices([32]byte(a.id.NodeID)); n != 2 {
		t.Fatalf("M links %d devices to the sender's account, want 2", n)
	}
}
