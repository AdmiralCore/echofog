package chat

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// memKV is a store.KV in memory; puts counts the writes.
type memKV struct {
	mu   sync.Mutex
	m    map[string][]byte
	puts int
}

func newMemKV() *memKV { return &memKV{m: map[string][]byte{}} }

func (k *memKV) Get(key []byte) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[string(key)]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte(nil), v...), nil
}
func (k *memKV) Put(key, v []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.puts++
	k.m[string(key)] = append([]byte(nil), v...)
	return nil
}
func (k *memKV) PutTTL(key, v []byte, _ time.Duration) error { return k.Put(key, v) }
func (k *memKV) Delete(key []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, string(key))
	return nil
}
func (k *memKV) Has(key []byte) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	_, ok := k.m[string(key)]
	return ok, nil
}
func (k *memKV) Scan(prefix []byte, limit int) ([]store.Entry, error) {
	return k.ScanFrom(prefix, nil, limit)
}
func (k *memKV) ScanFrom(prefix, start []byte, limit int) ([]store.Entry, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var ks []string
	for key := range k.m {
		if bytes.HasPrefix([]byte(key), prefix) && (start == nil || key > string(start)) {
			ks = append(ks, key)
		}
	}
	sort.Strings(ks)
	var out []store.Entry
	for _, key := range ks {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, store.Entry{Key: []byte(key), Value: append([]byte(nil), k.m[key]...)})
	}
	return out, nil
}

// kenv is a world whose peers look each other up through a KnownDir.
type kenv struct {
	w       *world
	mu      sync.Mutex
	dhtDown bool
	dhtN    int
	bundleN map[[32]byte]int
	bundle  func(dev [32]byte) ([]byte, error) // nil: the device's own Bundle()
	live    map[[32]byte]bool
	direct  bool
	hash    map[[32]byte][]byte
	books   map[[32]byte]*objects.CardBook
	kvs     map[[32]byte]*memKV
	dirs    map[[32]byte]*KnownDir
	maxAcc  int
	block   chan struct{} // when set, the DHT does not answer until it is closed or the context ends
	protect func([32]byte) bool
}

func newKenv(t *testing.T) *kenv {
	w := newWorld(t)
	e := &kenv{w: w, bundleN: map[[32]byte]int{}, live: map[[32]byte]bool{}, direct: true, hash: map[[32]byte][]byte{},
		books: map[[32]byte]*objects.CardBook{}, kvs: map[[32]byte]*memKV{}, dirs: map[[32]byte]*KnownDir{}}
	w.tune = func(sc *ServiceConfig) { sc.Dir = e.dirFor(sc.Self.Node) }
	return e
}

type kdht struct{ e *kenv }

func (d kdht) Resolve(ctx context.Context, node [32]byte) (*dht.Resolved, error) {
	d.e.mu.Lock()
	d.e.dhtN++
	down := d.e.dhtDown
	d.e.mu.Unlock()
	if down {
		return nil, errors.New("dht down")
	}
	d.e.mu.Lock()
	blk := d.e.block
	d.e.mu.Unlock()
	if blk != nil {
		select {
		case <-blk:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return (*dirFake)(d.e.w).Resolve(ctx, node)
}

type kbundle struct{ e *kenv }

func (b kbundle) Bundle(ctx context.Context, dev [32]byte) ([]byte, error) {
	b.e.mu.Lock()
	b.e.bundleN[dev]++
	f := b.e.bundle
	b.e.mu.Unlock()
	if f != nil {
		return f(dev)
	}
	b.e.w.mu.Lock()
	p := b.e.w.byDev[dev]
	b.e.w.mu.Unlock()
	if p == nil {
		return nil, errors.New("no such device")
	}
	return p.cr.Bundle()
}

func (e *kenv) cfg(self [32]byte) KnownDirConfig {
	book := e.books[self]
	if book == nil {
		book = objects.NewCardBookAt(e.w.clock.Now)
		e.books[self] = book
	}
	kv := e.kvs[self]
	if kv == nil {
		kv = newMemKV()
		e.kvs[self] = kv
	}
	return KnownDirConfig{
		DHT: kdht{e}, Book: book, Link: kbundle{e}, KV: kv, Now: e.w.clock.Now, MaxAccounts: e.maxAcc, Protected: e.protect,
		Live:        func(d [32]byte) bool { e.mu.Lock(); defer e.mu.Unlock(); return e.live[d] },
		Direct:      func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.direct },
		PrekeysHash: func(d [32]byte) []byte { e.mu.Lock(); defer e.mu.Unlock(); return e.hash[d] },
	}
}

func (e *kenv) dirFor(self [32]byte) *KnownDir {
	if d := e.dirs[self]; d != nil {
		return d
	}
	d, err := NewKnownDir(e.cfg(self))
	if err != nil {
		e.w.t.Fatal(err)
	}
	e.dirs[self] = d
	return d
}

// restart rebuilds the directory of a peer over the same store and book.
func (e *kenv) restart(self [32]byte) *KnownDir {
	delete(e.dirs, self)
	return e.dirFor(self)
}

// know puts the device list of b into the book of a, as a card of b would have.
func (e *kenv) know(a, b *peer) {
	e.dirFor(a.self.Node)
	if err := e.books[a.self.Node].AddDeviceList(b.dl); err != nil {
		e.w.t.Fatal(err)
	}
}

func (e *kenv) calls() (dhtN, bundleN int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range e.bundleN {
		bundleN += n
	}
	return e.dhtN, bundleN
}

// newPeer makes a peer; background refreshes must end before it closes (cleanups run last in, first out).
func (e *kenv) newPeer() *peer {
	p := e.w.newPeer()
	e.w.t.Cleanup(func() {
		for _, d := range e.dirs {
			d.wait()
		}
	})
	return p
}

func (e *kenv) pair() (a, b *peer) {
	a, b = e.newPeer(), e.newPeer()
	e.know(a, b)
	e.know(b, a)
	e.live[a.self.Device], e.live[b.self.Device] = true, true
	return
}

// R1: with the DHT down, a message to a contact the node can reach is delivered.
func TestKnownDirDeliversWithoutTheDHT(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.dhtDown = true
	e.w.send(a, b, "hello")
	for i := 0; i < 3; i++ {
		e.w.tick(a, b)
	}
	if got := b.texts(); len(got) != 1 || got[0] != "hello" {
		t.Fatalf("b got %v", got)
	}
}

// The prekeys come once; the next send needs neither the device nor the DHT again.
func TestKnownDirKeepsThePrekeys(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.dhtDown = true
	for _, s := range []string{"one", "two", "three"} {
		e.w.send(a, b, s)
		e.w.tick(a, b)
	}
	if got := len(b.texts()); got != 3 {
		t.Fatalf("b got %d messages", got)
	}
	e.mu.Lock()
	n := e.bundleN[b.self.Device]
	e.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d BUNDLE_GET to b, want 1", n)
	}
}

// R11: where a direct connection may not be opened, no bundle is asked for: the DHT answers, or the send waits.
func TestKnownDirDoesNotConnectWhereDirectIsNotAllowed(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.direct = false
	ctx := context.Background()
	e.dhtDown = true
	if _, err := e.dirFor(a.self.Node).Resolve(ctx, b.self.Node); err == nil {
		t.Fatal("resolved with the DHT down and no direct connection")
	}
	if _, bn := e.calls(); bn != 0 {
		t.Fatalf("%d BUNDLE_GET without a direct connection", bn)
	}
	e.dhtDown = false
	e.w.clock.Add(2 * time.Minute) // the DHT is tried again a minute after a failure
	res, err := e.dirFor(a.self.Node).Resolve(ctx, b.self.Node)
	if err != nil || len(res.Prekeys) == 0 {
		t.Fatalf("DHT answer: %v %v", res, err)
	}
	if _, bn := e.calls(); bn != 0 {
		t.Fatalf("%d BUNDLE_GET without a direct connection", bn)
	}
}

// The BUNDLE_GET goes at most once per device per five minutes.
func TestKnownDirBundleGetRate(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.dhtDown = true
	e.bundle = func([32]byte) ([]byte, error) { return nil, errors.New("no answer") }
	d := e.dirFor(a.self.Node)
	for i := 0; i < 5; i++ {
		if _, err := d.Resolve(context.Background(), b.self.Node); err == nil {
			t.Fatal("resolved without any answer")
		}
	}
	if _, bn := e.calls(); bn != 1 {
		t.Fatalf("%d BUNDLE_GET in a row, want 1", bn)
	}
	e.w.clock.Add(6 * time.Minute)
	_, _ = d.Resolve(context.Background(), b.self.Node)
	if _, bn := e.calls(); bn != 2 {
		t.Fatalf("%d BUNDLE_GET after the pause, want 2", bn)
	}
}

// R5: a bundle of another device is refused; a refused bundle keeps nothing.
func TestKnownDirRefusesAForeignBundle(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	c := e.newPeer()
	e.dhtDown = true
	e.bundle = func([32]byte) ([]byte, error) { return c.cr.Bundle() } // signed by c, not by b
	if _, err := e.dirFor(a.self.Node).Resolve(context.Background(), b.self.Node); err == nil {
		t.Fatal("a bundle of another device was taken")
	}
}

// R5: a bundle of the right device with another identity key does not replace the kept one.
func TestKnownDirRefusesABundleWithAnotherIdentityKey(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil { // keeps b's prekeys
		t.Fatal(err)
	}
	// the same device key with a new identity key: a second key store for the same device
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: b.key})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ids, err := store.NewIDs(b.key)
	if err != nil {
		t.Fatal(err)
	}
	defer ids.Close()
	cr2, err := chatcrypto.New(chatcrypto.Config{Device: b.tw.Device, Store: st.Store, IDs: ids, Now: e.w.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer cr2.Close()
	raw, err := cr2.Bundle()
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := objects.VerifyPrekeys(raw, e.w.clock.Now())
	if bytes.Equal(p2.Body.GetIk(), b.prekeys().Body.GetIk()) {
		t.Skip("the identity key does not depend on the store")
	}
	e.dhtDown = true
	e.bundle = func([32]byte) ([]byte, error) { return raw, nil }
	e.w.clock.Add(6 * time.Minute)
	d.Report(b.self.Node, b.self.Device, ReasonRefused) // stale: a fresh bundle is wanted
	res, err := d.Resolve(context.Background(), b.self.Node)
	if err != nil {
		t.Fatal(err) // the kept prekeys still serve
	}
	for _, p := range res.Prekeys {
		if bytes.Equal(p.Body.GetIk(), p2.Body.GetIk()) {
			t.Fatal("a bundle with another identity key replaced the kept one")
		}
	}
}

// R3: a higher-seq device list without the device: it is not addressed, however much is kept.
func TestKnownDirDropsADeviceTheNewestListRemoves(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	other, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Destroy()
	now := e.w.clock.Now()
	raw, err := b.tw.Account.SealDeviceList(2, uint64(now.Add(identity.DeviceListLifetime).Unix()),
		[]identity.DeviceEntry{{Key: other.Device.Public(), Added: now, Primary: true}})
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.books[a.self.Node].AddDeviceList(dl); err != nil {
		t.Fatal(err)
	}
	e.dhtDown = true
	res, err := d.Resolve(context.Background(), b.self.Node)
	if err == nil {
		for _, p := range res.Prekeys {
			if p.DeviceID == b.self.Device {
				t.Fatal("the removed device is still addressed")
			}
		}
	}
}

// R4: an older device list from the DHT does not replace a newer one in the book.
func TestKnownDirDoesNotRollBackTheDeviceList(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	now := e.w.clock.Now()
	raw, err := b.tw.Account.SealSingleDeviceList(b.tw.Device, 9, now)
	if err != nil {
		t.Fatal(err)
	}
	newer, _ := objects.VerifyDeviceList(raw, now)
	if err := e.books[a.self.Node].AddDeviceList(newer); err != nil {
		t.Fatal(err)
	}
	e.w.clock.Add(7 * time.Hour) // a refresh is due; the DHT knows the seq-1 list only
	d := e.dirFor(a.self.Node)
	res, err := d.Resolve(context.Background(), b.self.Node)
	if err != nil {
		t.Fatal(err)
	}
	if res.Devices.Env.Seq != 9 || e.books[a.self.Node].DeviceList(b.self.Node).Env.Seq != 9 {
		t.Fatalf("rolled back to seq %d", res.Devices.Env.Seq)
	}
}

// R12: the six hours count from the local check, not from the signature of the list.
func TestKnownDirRefreshCountsFromTheLocalCheck(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.w.clock.Add(3 * 24 * time.Hour) // the list is three days old
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	d.wait()
	n0, _ := e.calls()
	for i := 0; i < 5; i++ {
		if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := e.calls(); n != n0 {
		t.Fatalf("%d DHT lookups for data checked a moment ago", n-n0)
	}
	e.w.clock.Add(7 * time.Hour)
	e.dhtDown = true
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatalf("a failing refresh failed the lookup: %v", err) // R9
	}
	d.wait()
	if n, _ := e.calls(); n != n0+1 {
		t.Fatalf("%d DHT lookups after six hours, want 1", n-n0)
	}
}

// R8 / Z2: a refusal marks the data stale; the DHT is tried, but the known data stays the fallback.
func TestKnownDirStaleKeepsTheFallback(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	d.wait()
	e.dhtDown = true
	n0, _ := e.calls()
	d.Report(b.self.Node, b.self.Device, ReasonRefused)
	for i := 0; i < 3; i++ {
		res, err := d.Resolve(context.Background(), b.self.Node)
		if err != nil || len(res.Prekeys) == 0 {
			t.Fatalf("the known data was erased by a refusal: %v", err)
		}
		d.wait()
	}
	if n, _ := e.calls(); n != n0+1 {
		t.Fatalf("%d DHT tries in a minute, want 1", n-n0)
	}
	e.dhtDown = false
	e.w.clock.Add(2 * time.Minute)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	d.wait()
	n1, _ := e.calls()
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.calls(); n != n1 {
		t.Fatal("still stale after a DHT answer")
	}
}

// A key mismatch drops what was kept for the device, and no bundle of that device is trusted until the DHT answers (K4).
func TestKnownDirKeyMismatchBlocksBundlesUntilTheDHTAnswers(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.dhtDown = true
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil { // by BUNDLE_GET
		t.Fatal(err)
	}
	d.wait()
	_, n0 := e.calls()
	d.Report(b.self.Node, b.self.Device, ReasonKeyMismatch)
	e.w.clock.Add(6 * time.Minute)
	if res, err := d.Resolve(context.Background(), b.self.Node); err == nil {
		t.Fatalf("a bundle was taken after a key mismatch: %v", res.Prekeys[0].DeviceID)
	}
	d.wait()
	if _, n := e.calls(); n != n0 {
		t.Fatalf("%d BUNDLE_GET to a device whose key did not match", n-n0)
	}
	e.dhtDown = false
	e.w.clock.Add(2 * time.Minute)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatalf("the DHT answer did not lift the block: %v", err)
	}
}

// K1: lookups from several goroutines (chat, files/2) while the service reports.
func TestKnownDirConcurrent(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	d := e.dirFor(a.self.Node)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 150; n++ {
				ctx := context.Background()
				if i%4 != 0 {
					ctx = WithFreshStart(ctx)
				}
				_, _ = d.Resolve(ctx, b.self.Node)
				e.w.clock.Add(6 * time.Minute)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for n := 0; n < 600; n++ {
			d.Report(b.self.Node, b.self.Device, ReasonStarted)
			d.Report(b.self.Node, b.self.Device, ReasonRefused)
		}
	}()
	wg.Wait()
	d.wait()
}

// K2: a DHT that does not answer must not delay a send to a contact whose data is known.
func TestKnownDirSilentDHTDoesNotDelayTheSend(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	d := e.dirFor(a.self.Node)
	e.block = make(chan struct{})
	t.Cleanup(func() { close(e.block) })
	for i := 0; i < 3; i++ {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := d.Resolve(ctx, b.self.Node)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 300*time.Millisecond {
			t.Fatalf("send %d waited %v for a silent DHT", i, took)
		}
		e.w.clock.Add(61 * time.Second)
	}
}

// K3: a device list past its own term is not used, however fresh the prekeys.
func TestKnownDirDoesNotUseAnExpiredDeviceList(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	now := e.w.clock.Now()
	raw, err := b.tw.Account.SealDeviceList(5, uint64(now.Add(time.Hour).Unix()),
		[]identity.DeviceEntry{{Key: b.tw.Device.Public(), Added: now, Primary: true}})
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.books[a.self.Node].AddDeviceList(dl); err != nil {
		t.Fatal(err)
	}
	e.dhtDown = true
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	e.w.clock.Add(2 * time.Hour)
	if res, err := d.Resolve(context.Background(), b.self.Node); err == nil {
		t.Fatalf("an expired device list was used: seq %d", res.Devices.Env.Seq)
	}
}

// R7: a DHT answer is written to the book, and to the store only when something changed.
func TestKnownDirWritesOnlyOnChange(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.books[a.self.Node] = objects.NewCardBookAt(e.w.clock.Now) // nothing known: the DHT answers
	delete(e.dirs, a.self.Node)
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	if e.books[a.self.Node].DeviceList(b.self.Node) == nil {
		t.Fatal("the DHT answer did not update the book")
	}
	step := func() {
		d.Report(b.self.Node, b.self.Device, ReasonRefused)
		e.w.clock.Add(10 * time.Second)
		if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
			t.Fatal(err)
		}
		d.wait()
	}
	step() // may fetch a bundle: one write
	puts := e.kvs[a.self.Node].puts
	for i := 0; i < 4; i++ {
		step()
	}
	if got := e.kvs[a.self.Node].puts; got != puts {
		t.Fatalf("%d store writes for answers that changed nothing", got-puts)
	}
}

// R10: what was kept survives a restart (verified again); the used flag survives too; an expired record is dropped.
func TestKnownDirRestart(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.dhtDown = true
	d := e.dirFor(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	_, n0 := e.calls()
	d = e.restart(a.self.Node)
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	if _, n := e.calls(); n != n0 {
		t.Fatal("the kept prekeys did not survive a restart")
	}
	// used: a new Start must not take the same one-time prekey again
	d.Report(b.self.Node, b.self.Device, ReasonStarted)
	d = e.restart(a.self.Node)
	e.w.clock.Add(6 * time.Minute)
	if _, err := d.Resolve(WithFreshStart(context.Background()), b.self.Node); err != nil {
		t.Fatal(err)
	}
	if _, n := e.calls(); n != n0+1 {
		t.Fatalf("a used one-time prekey was offered again after a restart (%d bundles)", n-n0)
	}
	// expired: past every lifetime nothing is served
	e.w.clock.Add(60 * 24 * time.Hour)
	e.bundle = func([32]byte) ([]byte, error) { return nil, errors.New("gone") }
	d = e.restart(a.self.Node)
	if res, err := d.Resolve(context.Background(), b.self.Node); err == nil && len(res.Prekeys) > 0 {
		t.Fatal("expired data was served")
	}
}

// Z7: a card that names other prekeys than the kept ones sends the lookup to the device.
func TestKnownDirPrekeysHashMismatchAsksTheDevice(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	d := e.dirFor(a.self.Node)
	e.direct = false                                                        // no bundle: the DHT copy is kept
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil { // kept: the DHT copy
		t.Fatal(err)
	}
	e.direct = true
	e.mu.Lock()
	e.hash[b.self.Device] = bytes.Repeat([]byte{7}, 32) // the card names something else
	e.mu.Unlock()
	e.dhtDown = true
	e.w.clock.Add(6 * time.Minute)
	_, n0 := e.calls()
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil {
		t.Fatal(err)
	}
	if _, n := e.calls(); n != n0+1 {
		t.Fatalf("a rotated prekeys hash did not send a BUNDLE_GET (%d)", n-n0)
	}
}

// Bound of the kept data: contacts are evicted last. (Few peers: many nodes in one Windows test binary hang in memguard.)
func TestKnownDirBoundKeepsContacts(t *testing.T) {
	e := newKenv(t)
	var contact [32]byte
	e.maxAcc = 2 // before the first peer: the directory of a peer is built with the peer
	e.protect = func(n [32]byte) bool { return n == contact }
	a := e.newPeer()
	contactP, otherP, thirdP := e.newPeer(), e.newPeer(), e.newPeer()
	contact = contactP.self.Node
	d := e.dirFor(a.self.Node)
	// the non-contact is the newer one: only the contact policy can keep the older contact
	for _, p := range []*peer{contactP, otherP, thirdP} {
		if _, err := d.Resolve(context.Background(), p.self.Node); err != nil {
			t.Fatal(err)
		}
		e.w.clock.Add(time.Second)
	}
	e.dhtDown = true
	e.direct = false
	if _, err := d.Resolve(context.Background(), contactP.self.Node); err != nil {
		t.Fatalf("the contact was evicted: %v", err)
	}
	if _, err := d.Resolve(context.Background(), otherP.self.Node); err == nil {
		t.Fatal("the oldest non-contact is kept above the bound")
	}
	if _, err := d.Resolve(context.Background(), thirdP.self.Node); err != nil {
		t.Fatalf("the newest account was evicted: %v", err)
	}
}

type reportingDir struct {
	Directory
	f func(Reason)
}

func (r reportingDir) Report(_, _ [32]byte, why Reason) { r.f(why) }

// The service tells the directory about a Start and about a refusal.
func TestServiceReportsToTheDirectory(t *testing.T) {
	w := newWorld(t)
	got := map[Reason]int{}
	var mu sync.Mutex
	w.tune = func(sc *ServiceConfig) {
		sc.Dir = reportingDir{Directory: (*dirFake)(w), f: func(r Reason) { mu.Lock(); got[r]++; mu.Unlock() }}
	}
	a, b := w.newPeer(), w.newPeer()
	w.send(a, b, "x")
	w.tick(a, b)
	mu.Lock()
	started := got[ReasonStarted]
	mu.Unlock()
	if started == 0 {
		t.Fatal("no ReasonStarted after a first message")
	}
	// b loses its sessions (a fresh store): a's next message is answered with no-session or refused
	b.close()
	b.dir = t.TempDir()
	b.open()
	w.send(a, b, "y")
	w.tick(a, b)
	mu.Lock()
	defer mu.Unlock()
	if got[ReasonRefused] == 0 {
		t.Fatalf("no ReasonRefused after a refusal: %v", got)
	}
}

// Z4: a bundle that cannot be had (the contact's session is relayed: BUNDLE_GET is served on direct paths only) falls back
// to the DHT, not to an error.
func TestKnownDirFallsBackToTheDHTWhenTheBundleFails(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.bundle = func([32]byte) ([]byte, error) { return nil, errors.New("refused: not a direct path") }
	res, err := e.dirFor(a.self.Node).Resolve(context.Background(), b.self.Node)
	if err != nil || len(res.Prekeys) == 0 {
		t.Fatalf("no DHT fallback: %v", err)
	}
	if n, _ := e.calls(); n == 0 {
		t.Fatal("the DHT was not asked")
	}
}

// R4: older prekeys (a bundle replayed from before a rotation) never replace newer kept ones.
func TestKnownDirDoesNotRollBackThePrekeys(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	old := b.prekeys()
	e.w.clock.Add(25 * 24 * time.Hour) // b's prekeys are renewed: a higher seq
	newer := b.prekeys()
	if newer.Env.Seq <= old.Env.Seq {
		t.Skip("the prekeys were not renewed")
	}
	d := e.dirFor(a.self.Node)
	e.direct = false
	if _, err := d.Resolve(context.Background(), b.self.Node); err != nil { // keeps the newer ones (the DHT copy)
		t.Fatal(err)
	}
	e.direct = true
	e.dhtDown = true
	e.bundle = func([32]byte) ([]byte, error) { return old.Env.Raw, nil }
	e.w.clock.Add(6 * time.Minute)
	d.Report(b.self.Node, b.self.Device, ReasonRefused) // a fresh bundle is wanted
	res, err := d.Resolve(context.Background(), b.self.Node)
	if err != nil {
		t.Fatal(err)
	}
	if res.Prekeys[0].Env.Seq != newer.Env.Seq {
		t.Fatalf("rolled back to seq %d", res.Prekeys[0].Env.Seq)
	}
}

// R3: the DHT still serves the old list and prekeys of a removed device; the newest list in the book decides.
func TestKnownDirDHTCannotReviveARemovedDevice(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	other, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Destroy()
	now := e.w.clock.Now()
	raw, err := b.tw.Account.SealDeviceList(2, uint64(now.Add(identity.DeviceListLifetime).Unix()),
		[]identity.DeviceEntry{{Key: other.Device.Public(), Added: now, Primary: true}})
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.books[a.self.Node].AddDeviceList(dl); err != nil {
		t.Fatal(err)
	}
	e.direct = false // only the DHT, which still knows the seq-1 list
	res, err := e.dirFor(a.self.Node).Resolve(context.Background(), b.self.Node)
	if err == nil {
		for _, p := range res.Prekeys {
			if p.DeviceID == b.self.Device {
				t.Fatal("the DHT revived a removed device")
			}
		}
	}
}

// openLink is a link that can also ask over a session there is; the two ways are counted apart.
type openLink struct {
	kbundle
	open *int
}

func (l openLink) BundleOpen(ctx context.Context, dev [32]byte) ([]byte, error) {
	*l.open++
	return l.kbundle.Bundle(ctx, dev)
}

// Where a direct connection may not be opened, a session there is carries the BUNDLE_GET, and only that: without
// one nothing is asked.
func TestKnownDirAsksOverALiveSessionWhereDirectIsNotAllowed(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.direct, e.dhtDown, e.live[b.self.Device] = false, true, false
	asked := 0
	cfg := e.cfg(a.self.Node)
	cfg.Link = openLink{kbundle{e}, &asked}
	d, err := NewKnownDir(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(context.Background(), b.self.Node); err == nil || asked != 0 {
		t.Fatalf("no session: err %v, %d asked", err, asked)
	}
	e.live[b.self.Device] = true
	e.w.clock.Add(2 * time.Minute) // the DHT pause
	res, err := d.Resolve(context.Background(), b.self.Node)
	if err != nil || len(res.Prekeys) == 0 || asked != 1 {
		t.Fatalf("over the session: %v, %d asked", err, asked)
	}
	if _, bn := e.calls(); bn != asked {
		t.Fatalf("%d requests, %d of them over the session: one opened a connection", bn, asked)
	}
}

// The same on the link the node uses: the session is gone between the look and the request, and nothing may open a new one.
func TestKnownDirOnAStreamLinkDialsNothingWhereDirectIsNotAllowed(t *testing.T) {
	e := newKenv(t)
	a, b := e.pair()
	e.direct, e.dhtDown, e.live[b.self.Device] = false, true, true
	dials, asked := 0, 0
	cfg := e.cfg(a.self.Node)
	cfg.Link = &StreamLink{
		Open: func(context.Context, [32]byte) (Stream, error) { // the one that calls a device
			dials++
			return nil, ErrNotConnected
		},
		OpenExisting: func(context.Context, [32]byte) (Stream, error) {
			asked++
			return nil, ErrNotConnected
		},
	}
	d, err := NewKnownDir(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Resolve(context.Background(), b.self.Node); err == nil || dials != 0 || asked != 1 {
		t.Fatalf("err %v, %d dials, %d asked over a session", err, dials, asked)
	}
}
