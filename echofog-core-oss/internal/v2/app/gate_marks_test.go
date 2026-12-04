package app_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// E29-PRIVACY-GATE-1c: the marks that order message requests.

const (
	seenKey = "app/request-seen/"
	seqKey  = "app/request-seq"
)

func markOf(t *testing.T, n *gNode, o *outsider) (uint64, bool) {
	t.Helper()
	v, err := n.rig.kv.Get([]byte(seenKey + o.hex()))
	if err != nil || len(v) != 8 {
		return 0, false
	}
	return binary.BigEndian.Uint64(v), true
}

func crowd(t *testing.T, w *gWorld, to *gNode, n int) []*outsider {
	t.Helper()
	var all []*outsider
	for i := 0; i < n; i++ {
		o := newOutsider(t, w)
		all = append(all, o)
		o.write(t, to, 1, w.clk.Now().UnixMilli())
	}
	return all
}

// The order of requests is a number the store keeps: marks that an older build wrote as times keep their order,
// and neither they nor a clock set back make a newer request look older.
func TestRequestsAreNumberedAndOldTimeMarksKeepTheirOrder(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	all := crowd(t, w, bob, app.MaxRequestChats)
	ahead := uint64(w.clk.Now().AddDate(10, 0, 0).UnixMilli()) // written while the clock was far ahead
	for i, o := range all {
		if err := bob.rig.kv.Put([]byte(seenKey+o.hex()), binary.BigEndian.AppendUint64(nil, ahead+uint64(i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := bob.rig.kv.Delete([]byte(seqKey)); err != nil {
		t.Fatal(err)
	}
	honest := crowd(t, w, bob, 1)[0]
	w.clk.off.Store(int64(-24 * 365 * time.Hour))
	later := crowd(t, w, bob, 1)[0]
	got := requests(t, bob)
	for name, o := range map[string]*outsider{"the new request": honest, "the one after the clock went back": later, "the third oldest": all[2]} {
		if _, ok := got[o.hex()]; !ok {
			t.Fatalf("%s is gone", name)
		}
	}
	for i := 0; i < 2; i++ {
		if _, ok := got[all[i].hex()]; ok {
			t.Fatalf("old request %d stayed", i)
		}
	}
	third, _ := markOf(t, bob, all[2])
	last, _ := markOf(t, bob, all[len(all)-1])
	h, _ := markOf(t, bob, honest)
	l, _ := markOf(t, bob, later)
	if !(third < last && last < h && h < l && l <= app.MaxRequestChats+2) {
		t.Fatalf("marks are no numbers in the order of appearance: %d %d %d %d", third, last, h, l)
	}
}

// A mark lives as long as its request: it goes when the request is removed or accepted, and an account whose
// first event the conversation did not take leaves none.
func TestTheMarkOfARequestLivesAsLongAsTheRequest(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	o := crowd(t, w, bob, 1)[0]
	if _, ok := markOf(t, bob, o); !ok {
		t.Fatal("a request without a mark")
	}
	if err := bob.app.DismissRequest(o.hex()); err != nil {
		t.Fatal(err)
	}
	if v, ok := markOf(t, bob, o); ok {
		t.Fatalf("the mark %d of a dismissed request stayed", v)
	}
	p := crowd(t, w, bob, 1)[0]
	if err := bob.app.AcceptRequest(p.hex(), ""); err != nil {
		t.Fatal(err)
	}
	if v, ok := markOf(t, bob, p); ok {
		t.Fatalf("the mark %d of an accepted request stayed", v)
	}
	// signed with a key that is not the author's
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	q := newOutsider(t, w)
	(&outsider{pub: q.pub, node: q.node, priv: other}).write(t, bob, 1, w.clk.Now().UnixMilli())
	if got := requests(t, bob); len(got) != 0 {
		t.Fatalf("a refused event made a request: %+v", got)
	}
	if v, ok := markOf(t, bob, q); ok {
		t.Fatalf("the mark %d of a refused event stayed", v)
	}
}
