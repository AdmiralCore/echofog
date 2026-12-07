package node_test

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// soakMark is what the process holds at one moment, after it was left to settle.
type soakMark struct {
	goroutines int
	heap       uint64
	stacks     map[string]int
}

// takeSoakMark waits until the goroutines stop going away, then collects.
func takeSoakMark() soakMark {
	n := runtime.NumGoroutine()
	for quiet, i := 0, 0; i < 100 && quiet < 10; i++ {
		time.Sleep(100 * time.Millisecond)
		if m := runtime.NumGoroutine(); m < n {
			n, quiet = m, 0
		} else {
			quiet++
		}
	}
	runtime.GC()
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return soakMark{goroutines: runtime.NumGoroutine(), heap: ms.HeapInuse, stacks: goroutineStacks()}
}

// goroutineStacks counts the goroutines by where they stand.
func goroutineStacks() map[string]int {
	var b bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&b, 1)
	out := map[string]int{}
	for _, block := range strings.Split(b.String(), "\n\n") {
		lines := strings.Split(block, "\n")
		var n int
		var where []string
		for _, l := range lines {
			if i := strings.Index(l, " @ "); i > 0 {
				_, _ = fmt.Sscanf(l[:i], "%d", &n)
			} else if f := strings.Fields(l); len(f) >= 4 && f[0] == "#" {
				where = append(where, f[2]+" "+f[3][strings.LastIndex(f[3], "/")+1:])
			}
		}
		if n > 0 {
			out[strings.Join(where, " | ")] += n
		}
	}
	return out
}

func grownStacks(a, b map[string]int) string {
	var lines []string
	for k, n := range b {
		if d := n - a[k]; d > 0 {
			lines = append(lines, fmt.Sprintf("+%d %s", d, k))
		}
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// A day of the node, compressed: what it does in an hour is done 24 times over, with the carrier clock
// moved on by the hour each time, and what the process holds at the end is what it held after the
// first hours. Run by name: go test -run LeakSoak.
func TestLeakSoak(t *testing.T) {
	if testing.Short() || !strings.Contains(flag.Lookup("test.run").Value.String(), "LeakSoak") {
		t.Skip("a soak: run it with -run LeakSoak")
	}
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

	// the first hours fill the caches and pools; the mark is taken after them
	const warm, day = 3, 24
	for h := range warm {
		hour(h)
	}
	first := takeSoakMark()
	// the count falls for a moment when idle sessions close: the mark is the highest of the first ones
	most := first.goroutines
	t.Logf("after hour %2d: goroutines %d, heap %d KB", warm, first.goroutines, first.heap>>10)
	var last soakMark
	for h := warm; h < day; h++ {
		hour(h)
		if (h+1)%3 == 0 {
			last = takeSoakMark()
			t.Logf("after hour %2d: goroutines %d, heap %d KB", h+1, last.goroutines, last.heap>>10)
			if h+1 <= 3*warm {
				most = max(most, last.goroutines)
			}
		}
	}
	t.Logf("done: %d reconnects, %d calls with media, %d letters stored", reconnected, talked, stored)
	if stored < 42*day*9/10 || talked < 2*day*9/10 {
		t.Fatalf("the day did not happen: %d letters, %d calls", stored, talked)
	}
	// far inside the 10 % that is asked of it: the count is steady to a few, and one goroutine left by
	// each call is already 30
	if last.goroutines > most+20 {
		t.Errorf("goroutines grew from %d to %d:\n%s", most, last.goroutines, grownStacks(first.stacks, last.stacks))
	}
	if last.heap > first.heap*11/10 {
		t.Errorf("the heap grew from %d KB to %d KB", first.heap>>10, last.heap>>10)
	}
}
