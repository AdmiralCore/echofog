package node_test

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// twoRelays is a caller and a callee, each connected to two relays, with a session through one.
type twoRelays struct {
	relays         []*reachRelay
	caller, callee *reachClient
	// lines[i] are the connections of the two clients to relay i: closing them is the relay dying.
	lines [2][]*memcarrier.Pair
	sess  *mux.Session
}

func newTwoRelays(t *testing.T, calleeCfg func(*node.Config)) *twoRelays {
	t.Helper()
	w := &twoRelays{relays: []*reachRelay{newReachRelay(t, nil), newReachRelay(t, nil)}}
	w.callee = reachClientWith(t, func(c *node.Config) {
		asBuilt(c)
		if calleeCfg != nil {
			calleeCfg(c)
		}
	})
	w.caller = reachClientWith(t, func(c *node.Config) {
		asBuilt(c)
		c.Files = true
	})
	for i, r := range w.relays {
		w.lines[i] = []*memcarrier.Pair{w.callee.joinPair(t, r), w.caller.joinPair(t, r)}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	link, _, err := w.callee.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, link)
	_, sess, err := w.caller.rt.Session(ctx, w.callee.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true})
	if err != nil {
		t.Fatalf("dial through a relay: %v", err)
	}
	w.sess = sess
	return w
}

// usedRelay is the relay whose circuit carries the session. Both may have taken a CONNECT: the one
// asked first can refuse, when the registration of the callee has not reached it yet.
func (w *twoRelays) usedRelay(t *testing.T) int {
	t.Helper()
	device := w.caller.rt.RelayUsedForTest(w.callee.id.DeviceID)
	for i, r := range w.relays {
		if r.id.DeviceID == device {
			return i
		}
	}
	t.Fatal("the session goes through neither relay")
	return -1
}

// killRelay ends the relay that carries the session: both clients lose their lines to it.
func (w *twoRelays) killRelay(t *testing.T) (other int) {
	t.Helper()
	used := w.usedRelay(t)
	for _, p := range w.lines[used] {
		_ = p.Server.Close()
	}
	return 1 - used
}

type countingStore struct {
	mu    sync.Mutex
	data  map[int][]byte
	puts  int
	n     int
	atPut func(count int)
}

func (s *countingStore) Have(i int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.data[i]
	return ok
}
func (s *countingStore) Count() int    { s.mu.Lock(); defer s.mu.Unlock(); return len(s.data) }
func (s *countingStore) Commit() error { return nil }
func (s *countingStore) Put(i int, d []byte) error {
	s.mu.Lock()
	s.data[i] = append([]byte(nil), d...)
	s.puts++
	n := len(s.data)
	s.mu.Unlock()
	if s.atPut != nil {
		s.atPut(n)
	}
	return nil
}

// A file of 6 MB is going through a relay when the relay dies: it goes on through the other one,
// with what is already here kept, and the file is the same.
func TestRelayDiesInTheMiddleOfAFile(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	w := newTwoRelays(t, func(c *node.Config) { c.Files = true })
	data := make([]byte, 6<<20)
	rand.New(rand.NewSource(7)).Read(data)
	sh, err := files.PrepareShare(bytes.NewReader(data), int64(len(data)), "data.bin", "application/octet-stream",
		[32]byte(w.callee.id.NodeID), [][32]byte{[32]byte(w.caller.id.NodeID)})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.callee.rt.Files().Add(sh); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store := &countingStore{data: map[int][]byte{}, n: sh.Offer.Chunks()}
	var once sync.Once
	var other int
	var killedAt time.Time
	store.atPut = func(count int) {
		if count >= store.n/4 {
			once.Do(func() { other = w.killRelay(t); killedAt = time.Now() })
		}
	}
	opens := 0
	for ctx.Err() == nil {
		_, st, err := w.caller.rt.Open(ctx, w.callee.id.DeviceID, service.Files, node.DialOpt{})
		if err == nil {
			opens++
			err = files.Fetch(ctx, st, sh.Offer, store, files.FetchOptions{})
		}
		if err == nil {
			break
		}
		t.Logf("fetch: %v", err)
		time.Sleep(200 * time.Millisecond)
	}
	if killedAt.IsZero() || store.Count() != store.n {
		t.Fatalf("killed=%v, %d of %d chunks", !killedAt.IsZero(), store.Count(), store.n)
	}
	t.Logf("done %v after the relay died, %d stream(s), %d puts of %d chunks", time.Since(killedAt), opens, store.puts, store.n)
	var got []byte
	for i := 0; i < store.n; i++ {
		got = append(got, store.data[i]...)
	}
	if !bytes.Equal(got, data) {
		t.Fatal("the file differs")
	}
	if store.puts != store.n {
		t.Fatalf("%d puts for %d chunks: what was here was fetched again", store.puts, store.n)
	}
	if w.relays[other].rt.RelayConnectsForTest() == 0 {
		t.Fatal("the transfer did not move to the other relay")
	}
}

// 50 letters are going when the relay dies: every one arrives, once. The sender writes 16 letters a second
// to a device (chat/pace.go), so the batch itself takes three seconds whatever the relay does: what the
// failover costs is measured on the first letter written after the death, and the rest is that pace.
func TestRelayDiesInTheMiddleOfABatchOfLetters(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	const killAt = 20 // letters written before the relay dies
	var mu sync.Mutex
	got := map[string]int{}
	var last, resumed time.Time
	w := newTwoRelays(t, func(c *node.Config) {
		c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			mu.Lock()
			got[in.Message.Text]++
			last = time.Now()
			if in.Message.Text == fmt.Sprint("letter ", killAt) {
				resumed = last
			}
			mu.Unlock()
			return nil
		}}
	})
	if err := w.caller.rt.IngestPeerCard(ownCard(t, w.callee.testNode, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	if err := w.callee.rt.IngestPeerCard(ownCard(t, w.caller.testNode, objects.ScopePeer)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var killedAt time.Time
	var other int
	for i := 0; i < 50; i++ {
		if i == killAt {
			other = w.killRelay(t)
			killedAt = time.Now()
		}
		if _, err := w.caller.rt.Chat().Send(ctx, [32]byte(w.callee.id.NodeID),
			&chatpb.PersonalMessageProto{Text: fmt.Sprint("letter ", i), Timestamp: time.Now().Unix()}); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitFor(t, 20*time.Second, "all 50 letters", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 50 })
	time.Sleep(3 * time.Second) // a late second copy would show by now
	mu.Lock()
	defer mu.Unlock()
	for text, n := range got {
		if n != 1 {
			t.Errorf("%q arrived %d times", text, n)
		}
	}
	// the first letter written after the death waits for the other relay and for the pace window the letters
	// before the death have filled (under a second)
	over, drain := resumed.Sub(killedAt), last.Sub(resumed)
	t.Logf("the letters went on %v after the relay died, the rest took %v", over, drain)
	if over > 2*time.Second {
		t.Errorf("the letters went on %v after the relay died, want at most 2 s", over)
	}
	// 30 letters at 16 a second are two more windows; one more is the margin
	if drain > 3*time.Second {
		t.Errorf("the rest of the batch took %v, want at most 3 s", drain)
	}
	if w.relays[other].rt.RelayConnectsForTest() == 0 {
		t.Error("the session did not move to the other relay")
	}
}
