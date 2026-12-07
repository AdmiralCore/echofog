package dht

import (
	"math/rand"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// A publication that stores nowhere is tried ever more rarely, and again soon after the network is
// back.
func TestAFailedPublicationGrowsAndStartsOverAfterAReturn(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	net := newFakeNet(t, 20, 10, false, rnd)
	for _, fn := range net.nodes {
		fn.mode = dead
	}
	card := buildCard(t, 7300, 1, srvNow, objects.ScopePublic, 0, testAddr("203.0.113.91", 4430))
	now := net.Now()
	cl := newTestClient(t, net, 8703, rnd, nil)
	if err := cl.Publish(card.Env.Raw); err != nil {
		t.Fatal(err)
	}
	wait := func() time.Duration {
		cl.pubMu.Lock()
		defer cl.pubMu.Unlock()
		for _, p := range cl.pubs {
			return p.next.Sub(now)
		}
		return 0
	}
	var waits []time.Duration
	for i := range 3 {
		if i > 0 { // the clock goes to the next try, not past the last one
			now = now.Add(waits[i-1])
			net.setClock(now)
		}
		cl.Step(ctxT(t))
		waits = append(waits, wait())
	}
	if waits[2] <= 5*time.Minute+time.Minute {
		t.Fatalf("pauses %v: they do not grow", waits)
	}
	for _, fn := range net.nodes {
		fn.mode = honest
	}
	cl.NetworkReturned()
	if w := wait(); w > 2*time.Second {
		t.Fatalf("after the return the publication waits %v", w)
	}
	now = now.Add(2 * time.Second)
	net.setClock(now)
	cl.Step(ctxT(t))
	if storesTotal(net) == 0 {
		t.Fatal("the record was not stored")
	}
}
