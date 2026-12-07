package names

import (
	"bytes"
	"crypto/sha256"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/keys"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// memKV is store.KV in memory.
type memKV struct {
	mu sync.Mutex
	m  map[string][]byte
	// readErr and writeErr make the store fail.
	readErr, writeErr error
}

func newKV() *memKV { return &memKV{m: map[string][]byte{}} }

func (k *memKV) Get(key []byte) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.readErr != nil {
		return nil, k.readErr
	}
	v, ok := k.m[string(key)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return bytes.Clone(v), nil
}

func (k *memKV) Put(key, value []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.writeErr != nil {
		return k.writeErr
	}
	k.m[string(key)] = bytes.Clone(value)
	return nil
}

func (k *memKV) PutTTL(key, value []byte, _ time.Duration) error { return k.Put(key, value) }

func (k *memKV) Delete(key []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.writeErr != nil {
		return k.writeErr
	}
	delete(k.m, string(key))
	return nil
}

func (k *memKV) ApplyBatch(sets []store.Entry, deletes [][]byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.writeErr != nil {
		return k.writeErr
	}
	for _, e := range sets {
		k.m[string(e.Key)] = bytes.Clone(e.Value)
	}
	for _, key := range deletes {
		delete(k.m, string(key))
	}
	return nil
}

// dump is a copy of everything stored.
func (k *memKV) dump() map[string]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]string{}
	for key, v := range k.m {
		out[key] = string(v)
	}
	return out
}

func (k *memKV) Has(key []byte) (bool, error) {
	_, err := k.Get(key)
	return err == nil, nil
}

func (k *memKV) Scan(prefix []byte, limit int) ([]store.Entry, error) {
	return k.ScanFrom(prefix, nil, limit)
}

func (k *memKV) ScanFrom(prefix, start []byte, limit int) ([]store.Entry, error) {
	if limit <= 0 || limit > store.MaxScanLimit {
		return nil, store.ErrBadLimit
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	var all []string
	for key := range k.m {
		if strings.HasPrefix(key, string(prefix)) && (start == nil || key > string(start)) {
			all = append(all, key)
		}
	}
	slices.Sort(all)
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]store.Entry, 0, len(all))
	for _, key := range all {
		out = append(out, store.Entry{Key: []byte(key), Value: bytes.Clone(k.m[key])})
	}
	return out, nil
}

func signerOf(t testing.TB, name string) *keys.Signer {
	t.Helper()
	seed := sha256.Sum256([]byte("names test " + name))
	s, err := keys.NewEd25519Signer(seed[:])
	require.NoError(t, err)
	return s
}

// world is a name server under a clock the test moves.
type world struct {
	t      testing.TB
	now    time.Time
	kv     *memKV
	key    *keys.Signer
	device [32]byte
	srv    *Server
}

func newWorld(t testing.TB, change ...func(*Config)) *world {
	t.Helper()
	w := &world{t: t, now: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC), kv: newKV(), key: signerOf(t, "server"), device: [32]byte{7, 7, 7}}
	w.start(change...)
	return w
}

// start opens the server over the same store, as after a restart.
func (w *world) start(change ...func(*Config)) {
	w.t.Helper()
	cfg := Config{KV: w.kv, Key: w.key, Device: w.device, Now: func() time.Time { return w.now },
		IsRelay: func([32]byte) bool { return true }, EntryLine: func(string) bool { return true }}
	for _, c := range change {
		c(&cfg)
	}
	srv, err := New(cfg)
	require.NoError(w.t, err)
	w.srv = srv
}

func (w *world) pass(d time.Duration) { w.now = w.now.Add(d) }

// body is a claim of the given name made now, one second after the previous call.
func (w *world) body(name string) *objpb.NameClaim {
	w.pass(time.Second)
	return &objpb.NameClaim{Kind: KindOfficial, Name: name, Issued: uint64(w.now.Unix()), Server: w.device[:]}
}

func (w *world) seal(who string, b *objpb.NameClaim) []byte {
	w.t.Helper()
	raw, err := SealClaim(signerOf(w.t, who), b)
	require.NoError(w.t, err)
	return raw
}

func (w *world) claim(who, name string, change ...func(*objpb.NameClaim)) Answer {
	w.t.Helper()
	b := w.body(name)
	for _, c := range change {
		c(b)
	}
	return w.srv.Claim(w.seal(who, b))
}

func findable(b *objpb.NameClaim) { b.Findable = true }
func released(b *objpb.NameClaim) { b.Release = true }

// holder is the account a lookup of name answers, "" when it answers nothing.
func (w *world) holder(name string, among ...string) string {
	w.t.Helper()
	w.pass(time.Second)
	a := w.srv.Lookup(name)
	require.Equal(w.t, StatusOK, a.Status)
	if len(a.Record) == 0 {
		return ""
	}
	rec, err := OpenRecord(a.Record, []keys.AKey{w.key.Public()}, w.now)
	require.NoError(w.t, err)
	require.Equal(w.t, name, rec.Claim.Body.GetName())
	for _, who := range among {
		if signerOf(w.t, who).Public().Equal(rec.Claim.Account) {
			return who
		}
	}
	return "?"
}
