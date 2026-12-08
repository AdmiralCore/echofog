package node_test

import (
	"bytes"
	"encoding/base64"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// The wires of the own devices (a card, the device list, what is known of a contact) are what another device wrote.
// Real ones changed at random, and junk, break nothing and add nothing. Not a go fuzz target: it takes two nodes.
func TestOwnWiresTakeAnyBytes(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	from := a.device.ID()
	card := node.OwnCardForTest(b.rt, from)
	list, err := node.CurrentDeviceListForTest(a.rt)
	if err != nil || len(card) == 0 {
		t.Fatalf("card %d bytes, list: %v", len(card), err)
	}
	account := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	seeds := []struct{ prefix, body string }{
		{devlink.CardPrefix, base64.StdEncoding.EncodeToString(card)},
		{devlink.ListPrefix, base64.StdEncoding.EncodeToString(list)},
		{chat.ContactWirePrefix, `{"a":"` + account + `","l":"AAAA","i":"CgA=","c":["AAAA",null],"p":[{"d":"` + account + `","s":"AAAA","t":9223372036854775807}]}`},
		{"fogself1:" + strings.Repeat("03", 32) + "|", base64.StdEncoding.EncodeToString(list)},
		{"fogd1", "anything"},
	}
	seq := node.OwnCardSeqForTest(b.rt, from)
	r := rand.New(rand.NewSource(1117))
	deadline := time.Now().Add(60 * time.Second)
	n := 0
	for ; n < 4000 && time.Now().Before(deadline); n++ {
		s := seeds[n%len(seeds)]
		body := []byte(s.body)
		for range 1 + r.Intn(4) {
			if len(body) == 0 {
				break
			}
			i := r.Intn(len(body))
			switch r.Intn(5) {
			case 0:
				body[i] = byte(r.Intn(256))
			case 1:
				body = body[:i]
			case 2:
				body = append(body[:i:i], body[min(len(body), i+1+r.Intn(8)):]...)
			case 3:
				body = append(body[:i:i], append(bytes.Repeat(body[i:i+1], 1+r.Intn(64)), body[i:]...)...)
			default:
				body[i] = "{}[]\",:0=A|"[r.Intn(11)]
			}
		}
		if err := node.DeliverOwnWireForTest(b.rt, from, s.prefix+string(body)); err != nil {
			t.Fatalf("wire %d: %v", n, err)
		}
	}
	if got := node.OwnCardSeqForTest(b.rt, from); got != seq {
		t.Fatalf("a changed card was taken: number %d, was %d", got, seq)
	}
	if b.rt.Revoked() {
		t.Fatal("junk removed the device")
	}
	t.Logf("%d wires", n)
}

// A wire longer than what it may carry is refused before it is decoded.
func TestAnOverlongOwnWireIsNotDecoded(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	long := strings.Repeat("A", 48<<10)
	weigh := func(meta string) uint64 {
		var before, after runtime.MemStats
		least := ^uint64(0)
		for range 20 {
			runtime.ReadMemStats(&before)
			_ = node.DeliverOwnWireForTest(b.rt, a.device.ID(), meta)
			runtime.ReadMemStats(&after)
			least = min(least, after.TotalAlloc-before.TotalAlloc)
		}
		return least
	}
	for _, prefix := range []string{devlink.CardPrefix, devlink.ListPrefix, chat.ContactWirePrefix, "fogself1:00|"} {
		meta := prefix + long
		// what the same delivery costs with nothing to decode
		base := weigh(prefix + "!")
		if got := weigh(meta); got > base+8<<10 {
			t.Errorf("%q with %d KiB: %d KiB more than with none", prefix, len(long)>>10, (got-base)>>10)
		}
	}
}
