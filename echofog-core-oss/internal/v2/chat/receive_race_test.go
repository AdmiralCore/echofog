package chat

import (
	"context"
	"fmt"
	"sync"
	"testing"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// held takes the envelope of a letter from a to b without handing it to b: b is away for the direct
// way and the envelope stays in its mailbox.
func (w *world) held(a, b *peer, text string) []byte {
	w.t.Helper()
	w.down[b.self.Device] = true
	w.send(a, b, text)
	w.tick(a)
	w.mu.Lock()
	defer w.mu.Unlock()
	envs := w.mail[b.self.Node]
	if len(envs) != 1 {
		w.t.Fatalf("%d envelopes in the mailbox, want 1", len(envs))
	}
	w.mail[b.self.Node] = nil
	w.down[b.self.Device] = false
	return envs[0]
}

// A letter goes two ways at once, so both copies may reach the recipient at the same instant: one
// from a DELIVER and one from the mailbox. One of them is the letter and the other is a duplicate;
// neither is refused.
func TestTwoCopiesAtOnceAreOneLetterAndADuplicate(t *testing.T) {
	w := newWorld(t)
	a, b := w.newPeer(), w.newPeer()
	w.send(a, b, "first")
	w.tick(a) // the session exists: what follows is a ratchet message
	const rounds = 40
	for i := 0; i < rounds; i++ {
		env := w.held(a, b, fmt.Sprintf("letter %d", i))
		var statuses [2]uint32
		var wg sync.WaitGroup
		start := make(chan struct{})
		for c := range statuses {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				statuses[c] = b.svc.Receive(context.Background(), env)
			}()
		}
		close(start)
		wg.Wait()
		ok, dup := 0, 0
		for _, s := range statuses {
			switch s {
			case chatpb.StatusOK:
				ok++
			case chatpb.StatusDuplicate:
				dup++
			}
		}
		if ok != 1 || dup != 1 {
			t.Fatalf("round %d: the two copies were answered %v, want one OK and one duplicate", i, statuses)
		}
	}
	b.evMu.Lock()
	defer b.evMu.Unlock()
	if len(b.inbox) != rounds+1 {
		t.Fatalf("%d messages came out of %d letters", len(b.inbox), rounds+1)
	}
}
