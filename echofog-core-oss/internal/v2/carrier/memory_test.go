package carrier

import (
	"context"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

type fakeKV struct {
	mu sync.Mutex
	m  map[string][]byte
	// afterGet, when set, runs after a Get has copied its value and released the store lock: a
	// test uses it to move the generation between the read and the check of Lookup.
	afterGet func()
}

func newFakeKV() *fakeKV { return &fakeKV{m: make(map[string][]byte)} }

func (k *fakeKV) Get(_ context.Context, key []byte) ([]byte, bool, error) {
	k.mu.Lock()
	v, ok := k.m[keyBytes(key)]
	var out []byte
	if ok {
		out = append([]byte(nil), v...)
	}
	hook := k.afterGet
	k.mu.Unlock()
	if hook != nil {
		hook()
	}
	if !ok {
		return nil, false, nil
	}
	return out, true, nil
}

func (k *fakeKV) Put(_ context.Context, key, value []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.m[keyBytes(key)] = append([]byte(nil), value...)
	return nil
}

func (k *fakeKV) Delete(_ context.Context, key []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, keyBytes(key))
	return nil
}

func keyBytes(b []byte) string { return string(b) }

func TestAddressKey(t *testing.T) {
	cases := []struct {
		name string
		addr *pb.Addr
		want string
	}{
		{"ipv4", &pb.Addr{Suite: objects.SuiteReality2TCP, Host: "203.0.113.20", Port: 443}, "203.0.113.20:443"},
		{"hostname", &pb.Addr{Suite: objects.SuiteNoise3, Host: "Peer.Example", Port: 8443}, "peer.example:8443"},
		{"ws2_default_port", &pb.Addr{Suite: objects.SuiteWS2, Url: "wss://Cover.Example/ws"}, "cover.example:443"},
		{"ws2_explicit_port", &pb.Addr{Suite: objects.SuiteWS2, Url: "wss://cover.example:8443/ws"}, "cover.example:8443"},
		{"empty", &pb.Addr{Suite: objects.SuiteWS2, Url: "://bad"}, ""},
		{"no_host", &pb.Addr{Suite: objects.SuiteNoise3, Port: 443}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := AddressKey(c.addr); got != c.want {
				t.Fatalf("AddressKey() = %q, want %q", got, c.want)
			}
		})
	}
}

func testMemory(t *testing.T, kv KV, addrs []netip.Addr, now func() time.Time) *Memory {
	t.Helper()
	return NewMemory(MemoryConfig{
		KV:         kv,
		LocalAddrs: func() []netip.Addr { return addrs },
		Now:        now,
		TTL:        30 * time.Minute,
	})
}

func TestMemoryRoundTrip(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	m := testMemory(t, kv, []netip.Addr{ipLocal, ipLocal2}, func() time.Time { return now })
	ctx := context.Background()
	if err := m.Remember(ctx, "203.0.113.20:443", objects.SuiteReality2TCP); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	suite, ok, err := m.Lookup(ctx, "203.0.113.20:443")
	if err != nil || !ok || suite != objects.SuiteReality2TCP {
		t.Fatalf("Lookup = (%d, %v, %v), want (tcp, true, nil)", suite, ok, err)
	}
	if _, ok, _ := m.Lookup(ctx, "203.0.113.21:443"); ok {
		t.Fatal("Lookup returned an entry for another address")
	}
}

func TestMemoryDependsOnNetworkFingerprint(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	ctx := context.Background()
	m1 := testMemory(t, kv, []netip.Addr{ipLocal, ipLocal2}, func() time.Time { return now })
	if err := m1.Remember(ctx, "peer:443", objects.SuiteNoise3); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	// The same set in another order is the same network.
	m2 := testMemory(t, kv, []netip.Addr{ipLocal2, ipLocal}, func() time.Time { return now })
	if _, ok, _ := m2.Lookup(ctx, "peer:443"); !ok {
		t.Fatal("Lookup on the same network with reordered addresses missed")
	}
	// A different network must not reuse the entry.
	m3 := testMemory(t, kv, []netip.Addr{ipBorder}, func() time.Time { return now })
	if _, ok, _ := m3.Lookup(ctx, "peer:443"); ok {
		t.Fatal("Lookup on another network returned the entry")
	}
}

func TestMemoryWithoutLocalAddresses(t *testing.T) {
	kv := newFakeKV()
	m := testMemory(t, kv, nil, time.Now)
	ctx := context.Background()
	if err := m.Remember(ctx, "peer:443", objects.SuiteNoise3); err != nil {
		t.Fatalf("Remember without addresses: %v", err)
	}
	if _, ok, _ := m.Lookup(ctx, "peer:443"); ok {
		t.Fatal("Lookup without a network fingerprint found an entry")
	}
	kv.mu.Lock()
	n := len(kv.m)
	kv.mu.Unlock()
	if n != 0 {
		t.Fatalf("unfingerprinted memory wrote %d keys", n)
	}
}

// A network change must not carry the preference of the old uplink, even when the local addresses
// look the same (SURV-2, RECONNECT NetworkChanged). The next network starts without the entry.
func TestMemoryForgetDropsTheCurrentNetwork(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	ctx := context.Background()
	addrs := []netip.Addr{ipLocal, ipLocal2}
	m := testMemory(t, kv, addrs, func() time.Time { return now })
	if err := m.Remember(ctx, "peer:443", objects.SuiteReality2TCP); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	if _, ok, _ := m.Lookup(ctx, "peer:443"); !ok {
		t.Fatal("the entry was not remembered")
	}
	m.Forget()
	if _, ok, _ := m.Lookup(ctx, "peer:443"); ok {
		t.Fatal("the memory survived a network change")
	}
	// The new network works normally.
	m2 := testMemory(t, kv, []netip.Addr{ipBorder}, func() time.Time { return now })
	if err := m2.Remember(ctx, "peer:443", objects.SuiteWS2); err != nil {
		t.Fatalf("Remember on the new network: %v", err)
	}
	if suite, ok, _ := m2.Lookup(ctx, "peer:443"); !ok || suite != objects.SuiteWS2 {
		t.Fatalf("the new network did not remember: %d %v", suite, ok)
	}
}

// H1: Forget must forget the network that was left, not the one the device is on now. NetworkChanged
// runs after the platform already reports the new addresses, and the process keeps one Memory: the
// new network must remember and read its own entry at once.
func TestMemoryForgetDoesNotKillTheNewNetwork(t *testing.T) {
	cases := []struct {
		name string
		next []netip.Addr
	}{
		{"new addresses", []netip.Addr{ipBorder}},
		{"the same addresses", []netip.Addr{ipLocal, ipLocal2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kv := newFakeKV()
			now := time.Unix(1_700_000_000, 0)
			ctx := context.Background()
			addrs := []netip.Addr{ipLocal, ipLocal2}
			m := NewMemory(MemoryConfig{
				KV:         kv,
				LocalAddrs: func() []netip.Addr { return addrs },
				Now:        func() time.Time { return now },
				TTL:        30 * time.Minute,
			})
			if err := m.Remember(ctx, "peer:443", objects.SuiteNoise3); err != nil {
				t.Fatalf("Remember: %v", err)
			}
			if _, ok, _ := m.Lookup(ctx, "peer:443"); !ok {
				t.Fatal("the entry was not remembered")
			}
			// The uplink changed; the callback already reports the new addresses when Forget runs.
			addrs = tc.next
			m.Forget()
			if _, ok, _ := m.Lookup(ctx, "peer:443"); ok {
				t.Fatal("Forget kept the preference of the old network")
			}
			if err := m.Remember(ctx, "peer:443", objects.SuiteWS2); err != nil {
				t.Fatalf("Remember on the new network: %v", err)
			}
			if suite, ok, _ := m.Lookup(ctx, "peer:443"); !ok || suite != objects.SuiteWS2 {
				t.Fatalf("the memory is dead on the new network after Forget: suite %d, ok %v", suite, ok)
			}
		})
	}
}

func TestMemoryDeletesExpiredEntries(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	m := testMemory(t, kv, []netip.Addr{ipLocal}, func() time.Time { return now })
	ctx := context.Background()
	if err := m.Remember(ctx, "peer:443", objects.SuiteNoise3); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	now = now.Add(DefaultMemoryTTL + time.Minute)
	if _, ok, _ := m.Lookup(ctx, "peer:443"); ok {
		t.Fatal("a stale entry was returned")
	}
	kv.mu.Lock()
	kept := len(kv.m)
	kv.mu.Unlock()
	if kept != 0 {
		t.Fatalf("%d expired entries stayed in the store", kept)
	}
}

// Fix2, finding 2: after a network change the keys of the old fingerprint are unreachable, so a
// lookup never comes back for them. Forget must delete what it wrote instead of leaving the
// records in v2/carrier/memory forever.
func TestMemoryForgetRemovesTheRecordsOfTheOldNetwork(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	addrs := []netip.Addr{ipLocal}
	m := NewMemory(MemoryConfig{
		KV:         kv,
		LocalAddrs: func() []netip.Addr { return addrs },
		Now:        func() time.Time { return now },
		TTL:        30 * time.Minute,
	})
	ctx := context.Background()
	for _, addr := range []string{"peer-a.example:443", "peer-b.example:443"} {
		if err := m.Remember(ctx, addr, objects.SuiteNoise3); err != nil {
			t.Fatalf("Remember: %v", err)
		}
	}
	kv.mu.Lock()
	before := len(kv.m)
	kv.mu.Unlock()
	if before != 2 {
		t.Fatalf("%d records before the change, want 2", before)
	}
	addrs = []netip.Addr{ipBorder} // the new uplink has another fingerprint
	m.Forget()
	kv.mu.Lock()
	kept := len(kv.m)
	kv.mu.Unlock()
	if kept != 0 {
		t.Fatalf("%d records of the previous generation stayed in the store", kept)
	}
	// The new network writes and reads its own record at once.
	if err := m.Remember(ctx, "peer-a.example:443", objects.SuiteWS2); err != nil {
		t.Fatalf("Remember on the new network: %v", err)
	}
	if suite, ok, _ := m.Lookup(ctx, "peer-a.example:443"); !ok || suite != objects.SuiteWS2 {
		t.Fatalf("the new network lost its record: suite %d, ok %v", suite, ok)
	}
}

// Fix2, finding 4: a record of another generation is deleted through the same Delete path as an
// expired one, not only left to the TTL.
func TestMemoryDeletesARecordOfAnotherGeneration(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	m := testMemory(t, kv, []netip.Addr{ipLocal}, func() time.Time { return now })
	ctx := context.Background()
	key, ok := m.key("peer:443")
	if !ok {
		t.Fatal("the network is not fingerprinted")
	}
	value := make([]byte, memoryValueLen)
	binary.BigEndian.PutUint64(value[:memoryTimeLen], uint64(now.UnixNano()))
	binary.BigEndian.PutUint32(value[memorySuiteAt:memorySuiteAt+memorySuiteLen], objects.SuiteNoise3)
	binary.BigEndian.PutUint64(value[memoryEpochAt:], 7777) // fresh by time, another generation
	if err := kv.Put(ctx, key, value); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, ok, err := m.Lookup(ctx, "peer:443"); err != nil || ok {
		t.Fatalf("Lookup(foreign generation) = (_, %v, %v), want (false, nil)", ok, err)
	}
	kv.mu.Lock()
	kept := len(kv.m)
	kv.mu.Unlock()
	if kept != 0 {
		t.Fatalf("%d records of another generation stayed in the store", kept)
	}
}

// Fix2, finding 3: Forget (and the Remember that follows it) may run between the read of a record
// and the generation check. The old value must not be taken for a dead record of the new
// generation: the fresh record must survive both the lookup and its own store key.
func TestMemoryLookupKeepsAFreshRecordAcrossAGeneration(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	m := testMemory(t, kv, []netip.Addr{ipLocal}, func() time.Time { return now })
	ctx := context.Background()
	if err := m.Remember(ctx, "peer:443", objects.SuiteNoise3); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	var once sync.Once
	kv.afterGet = func() {
		// Runs inside the read of Lookup, after the old value was copied: exactly the window the
		// acceptance report describes.
		once.Do(func() {
			m.Forget()
			if err := m.Remember(ctx, "peer:443", objects.SuiteWS2); err != nil {
				t.Errorf("Remember in the window: %v", err)
			}
		})
	}
	suite, ok, err := m.Lookup(ctx, "peer:443")
	if err != nil || !ok || suite != objects.SuiteWS2 {
		t.Fatalf("Lookup in the Forget window = (%d, %v, %v), want the fresh record (ws2, true, nil)", suite, ok, err)
	}
	kv.mu.Lock()
	kept := len(kv.m)
	kv.mu.Unlock()
	if kept != 1 {
		t.Fatalf("%d records, want the fresh one kept", kept)
	}
}

// The same window under load: Forget and Remember race with Lookup; the test is meaningful under
// -race and must never lose the record written after the last Forget.
func TestMemoryForgetRememberAndLookupRace(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	m := testMemory(t, kv, []netip.Addr{ipLocal}, func() time.Time { return now })
	ctx := context.Background()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			m.Forget()
			if err := m.Remember(ctx, "peer:443", objects.SuiteWS2); err != nil {
				t.Errorf("Remember: %v", err)
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			if _, _, err := m.Lookup(ctx, "peer:443"); err != nil {
				t.Errorf("Lookup: %v", err)
				return
			}
		}
	}()
	wg.Wait()
	if err := m.Remember(ctx, "peer:443", objects.SuiteWS2); err != nil {
		t.Fatalf("final Remember: %v", err)
	}
	if suite, ok, _ := m.Lookup(ctx, "peer:443"); !ok || suite != objects.SuiteWS2 {
		t.Fatalf("the final record was lost: suite %d, ok %v", suite, ok)
	}
}

func TestMemoryExpires(t *testing.T) {
	kv := newFakeKV()
	now := time.Unix(1_700_000_000, 0)
	nowFn := func() time.Time { return now }
	m := testMemory(t, kv, []netip.Addr{ipLocal}, nowFn)
	ctx := context.Background()
	if err := m.Remember(ctx, "peer:443", objects.SuiteReality2QUIC); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	now = now.Add(29 * time.Minute)
	if _, ok, _ := m.Lookup(ctx, "peer:443"); !ok {
		t.Fatal("fresh entry expired too early")
	}
	now = now.Add(2 * time.Minute)
	if _, ok, _ := m.Lookup(ctx, "peer:443"); ok {
		t.Fatal("stale entry was still returned")
	}
}

func TestMemoryErrors(t *testing.T) {
	ctx := context.Background()
	want := errors.New("kv down")
	kv := &errKV{err: want}
	m := testMemory(t, kv, []netip.Addr{ipLocal}, time.Now)
	if err := m.Remember(ctx, "peer:443", objects.SuiteNoise3); !errors.Is(err, want) {
		t.Fatalf("Remember error = %v, want %v", err, want)
	}
	if _, _, err := m.Lookup(ctx, "peer:443"); !errors.Is(err, want) {
		t.Fatalf("Lookup error = %v, want %v", err, want)
	}
}

type errKV struct{ err error }

func (k *errKV) Get(context.Context, []byte) ([]byte, bool, error) { return nil, false, k.err }
func (k *errKV) Put(context.Context, []byte, []byte) error         { return k.err }

func TestMemoryRejectsCorruptValue(t *testing.T) {
	kv := newFakeKV()
	m := testMemory(t, kv, []netip.Addr{ipLocal}, time.Now)
	ctx := context.Background()
	if err := m.Remember(ctx, "peer:443", objects.SuiteNoise3); err != nil {
		t.Fatalf("Remember: %v", err)
	}
	// Corrupt every stored value; Lookup must treat the entry as absent.
	kv.mu.Lock()
	for k := range kv.m {
		kv.m[k] = []byte{1}
	}
	kv.mu.Unlock()
	if _, ok, err := m.Lookup(ctx, "peer:443"); err != nil || ok {
		t.Fatalf("Lookup(corrupt) = (_, %v, %v), want (false, nil)", ok, err)
	}
}
