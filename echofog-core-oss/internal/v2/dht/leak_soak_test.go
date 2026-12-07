package dht

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/soaktest"
)

// A day of the DHT: records are renewed and published, a fifth of the nodes is gone each hour and
// comes back, buckets are refreshed and keys looked up. Run by name: go test -run LeakSoak.
func TestLeakSoakDHT(t *testing.T) {
	soaktest.Only(t)
	rnd := rand.New(rand.NewSource(17))
	net := newFakeNet(t, 60, 30, false, rnd)
	// the helper writes down every query: that record is not what is weighed
	client := newTestClient(t, net, 8900, rnd, func(c *ClientConfig) { c.OnQuery = nil })
	ctx := context.Background()
	seq, published, looked := uint64(0), 0, 0
	soaktest.Day(t, func(h int) {
		down := rnd.Perm(len(net.nodes))[:len(net.nodes)/5]
		for _, i := range down {
			net.nodes[i].mode = dead
		}
		seq++
		card := buildCard(t, 5252, seq, net.Now(), objects.ScopePublic, 0, testAddr("203.0.113.52", 4430))
		if err := client.Publish(card.Env.Raw); err != nil {
			t.Fatalf("hour %d: publish: %v", h, err)
		}
		client.PublishNow()
		for range 60 {
			net.setClock(net.Now().Add(time.Minute))
			client.Step(ctx)
		}
		client.cfg.Table.Refresh(ctx)
		for i := range 10 {
			if err := client.Lookup(ctx, sha256.Sum256([]byte(fmt.Sprint(h, i)))); err == nil {
				looked++
			}
			_, _ = client.Resolve(ctx, sha256.Sum256([]byte(fmt.Sprint("node", h, i))))
		}
		for _, i := range down {
			net.nodes[i].mode = honest
		}
		net.mu.Lock()
		published += len(net.storeLog)
		net.storeLog = nil // the test's own record is not what is weighed
		net.mu.Unlock()
	})
	t.Logf("done: %d stores, %d lookups", published, looked)
	if published == 0 || looked < 10*soaktest.Hours/2 {
		t.Fatalf("the day did not happen: %d stores, %d lookups", published, looked)
	}
}
