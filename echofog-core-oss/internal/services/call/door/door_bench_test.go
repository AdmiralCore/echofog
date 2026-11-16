package door

import (
	"testing"
	"time"
)

// What the door costs the coordinator: one challenge per knock and one signature check per join. Nothing
// of it runs per media unit: the door adds no frame and no byte to the media wire.

func BenchmarkAskAndJoinWithATicket(b *testing.B) {
	t := &testing.T{}
	r := newRig(t)
	k := r.kn
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r.clk.Add(6_000_000_000) // 6 s: the ask and join rates allow it
		ch, ok := r.door.Ask(k.dev, k.node)
		if !ok {
			b.Fatal("ask")
		}
		tk := r.ticket(r.host, k.dev, k.node, ch)
		r.door.dropSeat(k.dev)
		if ok, why := r.door.Join(k.dev, k.node, tk, []byte("sk"), ""); !ok {
			b.Fatal(why)
		}
	}
}

func BenchmarkRefusedJunkTicket(b *testing.B) {
	t := &testing.T{}
	r := newRig(t)
	junk := []byte("EFDT\x01not a ticket")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r.clk.Add(3_000_000_000)
		r.door.Join(r.kn.dev, r.kn.node, junk, []byte("sk"), "")
		r.door.mu.Lock()
		r.door.ignore = map[Peer]time.Time{}
		r.door.mu.Unlock()
	}
}
