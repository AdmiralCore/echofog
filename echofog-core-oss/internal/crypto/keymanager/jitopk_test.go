package keymanager

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

func countPrefix(st *mockStorage, prefix string) int {
	n := 0
	for k := range st.data {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

func TestJITBundlePrekeyIsUsableAndCounted(t *testing.T) {
	acc, st := testAccount(t)
	b, err := acc.CreateJITBundle()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.OneTimeKeys) != 1 || acc.StoredJITOPKs() != 1 || countPrefix(st, jitOPKPrefix) != 1 {
		t.Fatal("one handed-out prekey stored and counted")
	}
	if _, err := acc.ConsumeOPK(b.OneTimeKeys[0]); err != nil {
		t.Fatalf("the prekey of a JIT bundle must open: %v", err)
	}
	if acc.StoredJITOPKs() != 0 || countPrefix(st, jitOPKPrefix) != 0 {
		t.Fatal("a used prekey is gone and no longer counted")
	}
}

func storeAgedJIT(t *testing.T, acc *AccountManager, created time.Time) [32]byte {
	t.Helper()
	var pub [32]byte
	priv := make([]byte, 32)
	_, _ = rand.Read(pub[:])
	_, _ = rand.Read(priv)
	name := append([]byte(jitOPKPrefix), pub[:]...)
	sealed, err := acc.seal(name, timedSecret(created, priv))
	if err != nil {
		t.Fatal(err)
	}
	if err := acc.storage.Set(name, sealed); err != nil {
		t.Fatal(err)
	}
	return pub
}

func TestUnusedHandedOutPrekeysAreSwept(t *testing.T) {
	acc, _ := testAccount(t)
	old := storeAgedJIT(t, acc, time.Now().Add(-JITOPKRetention-time.Hour))
	fresh := storeAgedJIT(t, acc, time.Now().Add(-time.Hour))
	published, err := acc.CreateBundleWithOPKs(2)
	if err != nil {
		t.Fatal(err)
	}

	if left := acc.SweepJITOPKs(); left != 1 {
		t.Fatalf("%d handed-out prekeys left, want 1", left)
	}
	if _, err := acc.OpenOPK(old); err == nil {
		t.Fatal("a prekey handed out long ago and never used must go")
	}
	if _, err := acc.OpenOPK(fresh); err != nil {
		t.Fatal("a recent one stays")
	}
	for _, pub := range published.OneTimeKeys {
		if _, err := acc.OpenOPK(pub); err != nil {
			t.Fatal("the sweep must leave the prekeys of published bundles alone")
		}
	}
}

func TestHandedOutPrekeysAreCapped(t *testing.T) {
	acc, st := testAccount(t)
	published, err := acc.CreateBundleWithOPKs(2)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-2 * time.Hour)
	first := storeAgedJIT(t, acc, start)
	for i := 1; i < MaxJITOPKs; i++ {
		storeAgedJIT(t, acc, start.Add(time.Duration(i)*time.Second))
	}
	if _, err := acc.CreateJITBundle(); err != nil {
		t.Fatal(err)
	}
	if n := countPrefix(st, jitOPKPrefix); n > MaxJITOPKs || n != acc.StoredJITOPKs() {
		t.Fatalf("%d handed-out prekeys stored (counted %d), cap %d", n, acc.StoredJITOPKs(), MaxJITOPKs)
	}
	if acc.storage.Exists(append([]byte(jitOPKPrefix), first[:]...)) {
		t.Fatal("the oldest handed-out prekey goes first")
	}
	for _, pub := range published.OneTimeKeys {
		if _, err := acc.OpenOPK(pub); err != nil {
			t.Fatal("published prekeys are never evicted for handed-out ones")
		}
	}
}

// countingStorage counts the reads of prekeys.
type countingStorage struct {
	*mockStorage
	prekeyReads int
}

func (c *countingStorage) Get(key []byte) ([]byte, error) {
	if k := string(key); strings.HasPrefix(k, "spk:") || strings.HasPrefix(k, "kem:") {
		c.prekeyReads++
	}
	return c.mockStorage.Get(key)
}

// Anybody connected may ask for our bundle. Each answer has its own one-time prekey and is signed
// anew, but the keys the bundle is made of are not read, unsealed and derived again every time.
func TestBundleRequestsReuseTheKeys(t *testing.T) {
	st := &countingStorage{mockStorage: &mockStorage{data: map[string][]byte{}}}
	root := make([]byte, 64)
	_, _ = rand.Read(root)
	acc, err := NewKeyManager(root, st).GetAccount(0)
	if err != nil {
		t.Fatal(err)
	}
	first, err := acc.CreateJITBundle()
	if err != nil {
		t.Fatal(err)
	}
	st.prekeyReads = 0
	for i := 0; i < 20; i++ {
		b, err := acc.CreateJITBundle()
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyBundle(b); err != nil {
			t.Fatal(err)
		}
		if b.SignedPreKey != first.SignedPreKey || string(b.KEMPreKey) != string(first.KEMPreKey) ||
			b.OneTimeKeys[0] == first.OneTimeKeys[0] {
			t.Fatal("the same prekeys, a new one-time prekey each time")
		}
	}
	if st.prekeyReads != 0 {
		t.Fatalf("20 bundle requests read the prekeys %d times", st.prekeyReads)
	}

	// after a while they are gathered again (a prekey may have been replaced)
	acc.bundleKeys.at = time.Now().Add(-bundleKeysTTL)
	if _, err := acc.CreateJITBundle(); err != nil {
		t.Fatal(err)
	}
	if st.prekeyReads == 0 {
		t.Fatal("the bundle keys are gathered again once old")
	}
}

// A flood of requests cannot push out the prekeys of honest peers: those younger than JITMinAge stay, and
// when only they fill the table nothing more is handed out (PREKEY-EXHAUST-1).
func TestFreshHandedOutPrekeysAreNotEvicted(t *testing.T) {
	acc, st := testAccount(t)
	start := time.Now().Add(-time.Minute)
	var first [32]byte
	for i := 0; i < MaxJITOPKs; i++ {
		p := storeAgedJIT(t, acc, start.Add(time.Duration(i)*time.Millisecond))
		if i == 0 {
			first = p
		}
	}
	if _, err := acc.CreateJITBundle(); !errors.Is(err, ErrJITExhausted) {
		t.Fatalf("a full table of fresh prekeys: %v, want ErrJITExhausted", err)
	}
	if n := countPrefix(st, jitOPKPrefix); n != MaxJITOPKs {
		t.Fatalf("%d prekeys stored, want all %d kept", n, MaxJITOPKs)
	}
	if _, err := acc.OpenOPK(first); err != nil {
		t.Fatal("a fresh prekey was evicted")
	}
}

// A thousand grabs leave the room an honest peer needs.
func TestAThousandGrabsLeaveRoomForAnHonestPeer(t *testing.T) {
	acc, _ := testAccount(t)
	for i := 0; i < 1000; i++ {
		storeAgedJIT(t, acc, time.Now().Add(-time.Duration(i)*time.Second))
	}
	b, err := acc.CreateJITBundle()
	if err != nil || len(b.OneTimeKeys) != 1 {
		t.Fatalf("an honest peer after 1000 grabs: %v", err)
	}
	if _, err := acc.OpenOPK(b.OneTimeKeys[0]); err != nil {
		t.Fatal("the honest peer's prekey is not usable")
	}
}

// With less than a quarter of the room left, the prekeys nobody used within JITMinAge are cleared down to half the
// table before it is full: room is made in good time, not by a refusal at the last moment.
func TestTheTableIsRefilledBeforeItIsFull(t *testing.T) {
	acc, st := testAccount(t)
	acc.StoredJITOPKs() // the count is known: the sweep is not the first one
	old := time.Now().Add(-2 * time.Hour)
	for i := 0; i < MaxJITOPKs*8/10; i++ {
		storeAgedJIT(t, acc, old.Add(time.Duration(i)*time.Second))
	}
	acc.jitCount = MaxJITOPKs * 8 / 10 // what the table held when the count was kept
	if _, err := acc.CreateJITBundle(); err != nil {
		t.Fatal(err)
	}
	if n := countPrefix(st, jitOPKPrefix); n > MaxJITOPKs/2+1 {
		t.Fatalf("%d handed-out prekeys stored at 80 %% fill, want at most half the table", n)
	}
}

// A prekey evicted to make room still opens the init that names it for a day (it may have lain in a mailbox), then it is
// gone; used once, it is gone at once (PREKEY-EXHAUST-1b).
func TestAnEvictedPrekeyIsHeldForADay(t *testing.T) {
	acc, st := testAccount(t)
	acc.StoredJITOPKs()
	start := time.Now().Add(-2 * time.Hour)
	// a second apart: the date of a prekey is kept in whole seconds, and among equals none is the oldest
	first := storeAgedJIT(t, acc, start)
	for i := 1; i < MaxJITOPKs*8/10; i++ {
		storeAgedJIT(t, acc, start.Add(time.Duration(i)*time.Second))
	}
	acc.jitCount = MaxJITOPKs * 8 / 10
	if _, err := acc.CreateJITBundle(); err != nil {
		t.Fatal(err)
	}
	if acc.storage.Exists(append([]byte(jitOPKPrefix), first[:]...)) {
		t.Fatal("the oldest was not evicted")
	}
	if _, err := acc.OpenOPK(first); err != nil {
		t.Fatalf("a prekey evicted a moment ago does not open an init: %v", err)
	}
	if err := acc.DeleteOPK(first); err != nil {
		t.Fatal(err)
	}
	if _, err := acc.OpenOPK(first); err == nil {
		t.Fatal("a used prekey opens again")
	}
	if n := countPrefix(st, jitHeldPrefix); n > MaxJITOPKs {
		t.Fatalf("%d prekeys held, cap %d", n, MaxJITOPKs)
	}
}

func TestAHeldPrekeyIsGoneAfterADay(t *testing.T) {
	acc, st := testAccount(t)
	var pub [32]byte
	priv := make([]byte, 32)
	_, _ = rand.Read(pub[:])
	_, _ = rand.Read(priv)
	for _, c := range []struct {
		age  time.Duration
		open bool
	}{{2 * time.Hour, true}, {25 * time.Hour, false}} {
		name := append([]byte(jitHeldPrefix), pub[:]...)
		sealed, err := acc.seal(name, timedSecret(time.Now().Add(-c.age), priv))
		if err != nil {
			t.Fatal(err)
		}
		if err := acc.storage.Set(name, sealed); err != nil {
			t.Fatal(err)
		}
		if _, err := acc.OpenOPK(pub); (err == nil) != c.open {
			t.Fatalf("evicted %v ago: opens=%v, want %v", c.age, err == nil, c.open)
		}
	}
	if countPrefix(st, jitHeldPrefix) != 0 {
		t.Fatal("a prekey held past its day stays in the store")
	}
}

// usedWhileHeld runs a function in the middle of the move of a prekey to the held ones.
type usedWhileHeld struct {
	*mockStorage
	during func(pub [32]byte) // the prekey being moved
}

func (s *usedWhileHeld) Set(k, v []byte) error {
	if f := s.during; f != nil && strings.HasPrefix(string(k), jitHeldPrefix) {
		s.during = nil
		var pub [32]byte
		copy(pub[:], k[len(jitHeldPrefix):])
		f(pub)
	}
	return s.mockStorage.Set(k, v)
}

// A prekey used up while the sweep is moving it to the held ones is gone: it must not open a second init.
func TestAPrekeyUsedUpDuringASweepOpensNoMore(t *testing.T) {
	acc, st := testAccount(t)
	acc.StoredJITOPKs()
	start := time.Now().Add(-2 * time.Hour)
	for i := 0; i < MaxJITOPKs*8/10; i++ {
		storeAgedJIT(t, acc, start)
	}
	acc.jitCount = MaxJITOPKs * 8 / 10
	var moved [32]byte
	used := make(chan error, 1)
	acc.storage = &usedWhileHeld{mockStorage: st, during: func(pub [32]byte) {
		moved = pub
		go func() { used <- acc.DeleteOPK(pub) }()
		time.Sleep(200 * time.Millisecond) // the use-up is under way, the move is not over
	}}
	if _, err := acc.CreateJITBundle(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-used:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no prekey was moved, or the use-up hangs")
	}
	if _, err := acc.OpenOPK(moved); err == nil {
		t.Fatal("a used one-time prekey opens again")
	}
}
