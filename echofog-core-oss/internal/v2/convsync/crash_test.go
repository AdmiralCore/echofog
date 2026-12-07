package convsync

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
)

var errDead = errors.New("the process is gone")

type batcher interface {
	ApplyBatch(sets []store.Entry, deletes [][]byte) error
}

// dyingKV lets left writes through and then fails every one, as a killed process would: a batch is one write.
type dyingKV struct {
	store.KV
	left *int
}

func (k dyingKV) die() bool {
	if *k.left <= 0 {
		return true
	}
	*k.left--
	return false
}

func (k dyingKV) Put(key, v []byte) error {
	if k.die() {
		return errDead
	}
	return k.KV.Put(key, v)
}

func (k dyingKV) Delete(key []byte) error {
	if k.die() {
		return errDead
	}
	return k.KV.Delete(key)
}

func (k dyingKV) ApplyBatch(sets []store.Entry, dels [][]byte) error {
	if k.die() {
		return errDead
	}
	return k.KV.(batcher).ApplyBatch(sets, dels)
}

type who struct {
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
}

func newWho(t *testing.T) who {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return who{pub, priv}
}

func (w who) id() types.PeerID {
	var p types.PeerPublicKey
	copy(p[:], w.pub)
	return types.PeerPubKeyToID(p)
}

// crashStore opens one store for the whole test (each secret locks memory) and gives out namespaces of it.
func crashStore(t *testing.T) (func() store.KV, *store.IDs) {
	t.Helper()
	key := make([]byte, 32)
	key[0] = 7
	sk := secret.New(key)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); _ = st.Close(); sk.Destroy() })
	n := 0
	return func() store.KV { n++; return st.Store(fmt.Sprintf("crash/%d", n)) }, ids
}

func logOn(kv store.KV, ids *store.IDs, w who) *convlog.Log {
	return convlog.New(&kvStorage{kv: kv, ids: ids}, w.pub, func(b []byte) ([]byte, error) { return ed25519.Sign(w.priv, b), nil })
}

func checkOne(t *testing.T, l *convlog.Log, c convlog.Conv, author who, n int) {
	t.Helper()
	msgs, _, err := l.History(c, "", 50)
	if err != nil || len(msgs) != n {
		t.Fatalf("%d messages (%v), want %d", len(msgs), err, n)
	}
	m, _ := l.Meta(c)
	if len(m.Forks) != 0 || len(m.ChainForks) != 0 {
		t.Fatalf("an honest author looks like a forger: %v %v", m.Forks, m.ChainForks)
	}
	if l.AuthorSeq(c, author.id()) != uint64(n) {
		t.Fatalf("version vector %d, log %d", l.AuthorSeq(c, author.id()), n)
	}
}

// The process dies at every write of taking an event in; the sync hands it over again after the restart.
func TestCrashWhileIngesting(t *testing.T) {
	a, b := newWho(t), newWho(t)
	c, cb := convlog.DM(a.id(), b.id()), convlog.DM(b.id(), a.id())
	next, ids := crashStore(t)
	src := logOn(next(), ids, a)
	raw, _, err := src.AppendMessage(c, "hello", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 12; n++ {
		kv := next()
		left := n
		_, _, _ = logOn(dyingKV{kv, &left}, ids, b).Ingest(cb, raw)
		l := logOn(kv, ids, b)
		if _, _, err := l.Ingest(cb, raw); err != nil {
			t.Fatalf("died after %d writes: %v", n, err)
		}
		t.Logf("died after %d writes", n)
		checkOne(t, l, cb, a, 1)
	}
}

// The process dies at every write of writing its own message; what comes after the restart goes on with the chain.
func TestCrashWhileWriting(t *testing.T) {
	a, b := newWho(t), newWho(t)
	c, cb := convlog.DM(a.id(), b.id()), convlog.DM(b.id(), a.id())
	next, ids := crashStore(t)
	for n := 0; n < 12; n++ {
		kv := next()
		left := n
		raw1, _, err1 := logOn(dyingKV{kv, &left}, ids, a).AppendMessage(c, "first", 0, "", convlog.EventID{}, convlog.EventID{})
		l := logOn(kv, ids, a)
		raw2, _, err := l.AppendMessage(c, "second", 0, "", convlog.EventID{}, convlog.EventID{})
		if err != nil {
			t.Fatalf("died after %d writes: %v", n, err)
		}
		want := 1
		if m, _, _ := l.History(c, "", 10); len(m) == 2 {
			want = 2
		}
		if err1 == nil && want != 2 {
			t.Fatalf("died after %d writes: a message that was written is lost", n)
		}
		checkOne(t, l, c, a, want)
		// the other side takes what was written and sees one honest chain
		peer := logOn(next(), ids, b)
		if err1 == nil {
			if _, _, err := peer.Ingest(cb, raw1); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := peer.Ingest(cb, raw2); err != nil {
			t.Fatal(err)
		}
		if m, _ := peer.Meta(cb); len(m.Forks) != 0 {
			t.Fatalf("died after %d writes: the peer sees a fork", n)
		}
	}
}
