package convlog

import (
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/storage"
)

// brokenStorage fails every write while broken is set.
type brokenStorage struct {
	storage.Storage
	broken *bool
}

func (s brokenStorage) Set(k, v []byte) error {
	if *s.broken {
		return errors.New("disk full")
	}
	return s.Storage.Set(k, v)
}

func (s brokenStorage) Delete(k []byte) error {
	if *s.broken {
		return errors.New("disk full")
	}
	return s.Storage.Delete(k)
}

// A change of the members that was not written is not in the history held in memory either: until
// the same event comes again and is written, the log decides as if it had never seen it.
func TestAMemberEventThatWasNotWrittenIsForgotten(t *testing.T) {
	f, x, y := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("g1")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	var broken bool
	ly := New(brokenStorage{memStore(t), &broken}, y.pub, func(b []byte) ([]byte, error) { return ed25519.Sign(y.priv, b), nil })
	ly.SetGroupRules(rules)

	r := member(t, lf, c, roster(f, "owner", x, "member"))
	ingest(t, lx, c, r)
	ingest(t, ly, c, r)
	hi, _ := say(t, lx, c, "x was here")
	rm := member(t, lf, c, &MemberBody{Action: MemberRemove, Member: x.pub})

	broken = true
	if _, fresh, err := ly.Ingest(c, rm); fresh || !errors.Is(err, ErrStore) {
		t.Fatalf("a removal that was not written: %v %v", fresh, err)
	}
	broken = false
	if n := len(ly.Members(c)); n != 2 {
		t.Fatalf("%d members although the removal is nowhere", n)
	}
	ingest(t, ly, c, hi)
	if !texts(t, ly, c)["x was here"] {
		t.Fatal("x is silenced by a removal that is nowhere")
	}
	if _, fresh, err := ly.Ingest(c, rm); !fresh || err != nil {
		t.Fatalf("the same event again: %v %v", fresh, err)
	}
	if n := len(ly.Members(c)); n != 1 {
		t.Fatalf("%d members after the removal", n)
	}
}
