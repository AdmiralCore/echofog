package mailbox

import "testing"

// An anchor holds the mail of many accounts: its limits for the whole relay are above those of an
// ordinary node, both in letters and in bytes.
func TestAnAnchorTakesMailBeyondTheTotalsOfAnOrdinaryRelay(t *testing.T) {
	l := AnchorLimits()
	if l.TotalItems != 1_000_000 || l.TotalBytes != 2<<30 {
		t.Fatalf("an anchor holds %d letters, %d bytes", l.TotalItems, l.TotalBytes)
	}
	if d := DefaultLimits(); d.TotalItems != 100_000 || d.TotalBytes != 100<<20 {
		t.Fatalf("an ordinary relay holds %d letters, %d bytes", d.TotalItems, d.TotalBytes)
	}
	for name, held := range map[string]counter{"letters": {Items: 100_000}, "bytes": {Items: 1, Bytes: 100 << 20}} {
		for _, anchor := range []bool{true, false} {
			limits, want := DefaultLimits(), StatusFull
			if anchor {
				limits, want = AnchorLimits(), StatusStored
			}
			f := newFixture(t, func(c *Config) { c.Limits = &limits })
			p := f.peer(1)
			f.create(t, p, 0, false, 0)
			f.srv.mu.Lock()
			err := f.srv.addTotalLocked(false, int64(held.Items), int64(held.Bytes))
			f.srv.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if st, _ := f.deposit(t, p, []byte("one more"), 0); st != want {
				t.Fatalf("%s, anchor %v: status %d, want %d", name, anchor, st, want)
			}
		}
	}
}
