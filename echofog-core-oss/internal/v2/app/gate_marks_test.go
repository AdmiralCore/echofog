package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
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

// A request is numbered before anybody can see it: one that arrives while another is being taken in trims by the
// marks, and must not find the newer one without its own.
func TestAnArrivalInTheMiddleOfAnotherNeverCostsTheNewerRequest(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	spam := crowd(t, w, bob, app.MaxRequestChats)
	honest, next := newOutsider(t, w), newOutsider(t, w)
	arrived := false
	bob.eng.Log().OnChange(func(c convlog.Change) {
		if !arrived && c.Conv.ID == honest.conv(bob).ID {
			arrived = true
			next.write(t, bob, 1, w.clk.Now().UnixMilli()) // the chat of honest is there, its OnIncoming has not returned
		}
	})
	honest.write(t, bob, 1, w.clk.Now().UnixMilli())
	if !arrived {
		t.Fatal("the second request never arrived")
	}
	got := requests(t, bob)
	if _, ok := got[honest.hex()]; !ok {
		t.Fatal("the request that was being taken in is gone")
	}
	if _, ok := got[next.hex()]; !ok {
		t.Fatal("the request that arrived meanwhile is gone")
	}
	for i := 0; i < 2; i++ {
		if _, ok := got[spam[i].hex()]; ok {
			t.Fatalf("old request %d stayed", i)
		}
	}
}

func TestRequestsArrivingTogetherLoseNoneOfTheNewest(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	crowd(t, w, bob, app.MaxRequestChats)
	const n = 30
	var all []*outsider
	var letters []*chatpb.PersonalMessageProto
	for i := 0; i < n; i++ {
		o := newOutsider(t, w)
		all = append(all, o)
		letters = append(letters, &chatpb.PersonalMessageProto{ConvEvent: o.event(t, bob, 1, w.clk.Now().UnixMilli())})
	}
	var wg sync.WaitGroup
	for i := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bob.app.OnIncoming(context.Background(), all[i].node, letters[i])
		}()
	}
	wg.Wait()
	got := requests(t, bob)
	if len(got) != app.MaxRequestChats {
		t.Fatalf("%d requests, want %d", len(got), app.MaxRequestChats)
	}
	for i, o := range all {
		if _, ok := got[o.hex()]; !ok {
			t.Fatalf("request %d of the %d that came together is gone", i, n)
		}
		if _, ok := markOf(t, bob, o); !ok {
			t.Fatalf("request %d has no mark", i)
		}
	}
}

// The room of a request counts the messages held, whatever numbers their author gave them.
func TestNumbersWithGapsDoNotShrinkTheRoomOfARequest(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	o := newOutsider(t, w)
	for s := uint64(0); s < app.MaxRequestMessages+3; s++ {
		o.write(t, bob, 1000+2*s, int64(1000+s))
	}
	p, err := bob.app.ChatHistory(context.Background(), dmOf(o.node), "", 200)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Messages) != app.MaxRequestMessages {
		t.Fatalf("%d messages in a request, want %d", len(p.Messages), app.MaxRequestMessages)
	}
}
