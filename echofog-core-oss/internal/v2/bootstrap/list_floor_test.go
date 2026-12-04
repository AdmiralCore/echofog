package bootstrap_test

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// bootstrap-list.md section 2: the highest seq of every verified list stays the floor, after the
// list has expired too. A short list issued over a long one must not let the long one come back.

func sealTerm(t *testing.T, seq uint64, term time.Duration) []byte {
	t.Helper()
	raw, err := bootstrap.SealList(testSigner(t, 7), seq, uint64(testNow.Add(term).Unix()), listB+"\n")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func clockManager(t *testing.T, kv store.KV, builtin []byte, now *time.Time) *bootstrap.Manager {
	t.Helper()
	return bootstrap.OpenManager(bootstrap.ManagerConfig{
		Builtin: builtin, Keys: []keys.AKey{testSigner(t, 7).Public()}, KV: kv,
		Now: func() time.Time { return *now }, SaveCustom: func([]string) error { return nil },
	})
}

func TestAnExpiredStoredListStaysTheSeqFloor(t *testing.T) {
	kv := newMemKV()
	now := testNow
	builtin := sealTerm(t, 10, 30*24*time.Hour)
	short, long := sealTerm(t, 20, time.Hour), sealTerm(t, 15, 20*24*time.Hour)
	m := clockManager(t, kv, builtin, &now)
	if err := m.Offer(short); err != nil {
		t.Fatal(err)
	}
	refused := func(when string, m *bootstrap.Manager) {
		t.Helper()
		if err := m.Offer(long); !errors.Is(err, bootstrap.ErrListStale) {
			t.Fatalf("%s: the older list was not refused: %v", when, err)
		}
		if err := m.Check(long); !errors.Is(err, bootstrap.ErrListStale) {
			t.Fatalf("%s: the check passed the older list: %v", when, err)
		}
	}
	refused("while in force", m)
	refused("after a restart", clockManager(t, kv, builtin, &now))

	now = testNow.Add(2 * time.Hour)
	refused("expired in the same run", m)
	if m.Seq() != 10 || len(m.Builtin()) != 1 {
		t.Fatalf("the expired list is still in use: seq %d", m.Seq())
	}
	again := clockManager(t, kv, builtin, &now)
	refused("expired, after a restart", again)
	if again.Seq() != 10 {
		t.Fatalf("seq %d, want the list of the build", again.Seq())
	}
	// a newer one is taken as before
	if err := again.Offer(sealTerm(t, 21, 24*time.Hour)); err != nil || again.Seq() != 21 {
		t.Fatalf("a newer list: %v, seq %d", err, again.Seq())
	}
}

func TestAnExpiredBuiltinListStaysTheSeqFloor(t *testing.T) {
	now := testNow
	m := clockManager(t, newMemKV(), sealTerm(t, 30, -time.Hour), &now)
	if m.Seq() != 0 {
		t.Fatalf("an expired list of the build is in use: seq %d", m.Seq())
	}
	if err := m.Offer(sealTerm(t, 15, 24*time.Hour)); !errors.Is(err, bootstrap.ErrListStale) {
		t.Fatalf("a list older than the build's was taken: %v", err)
	}
	if err := m.Offer(sealTerm(t, 31, 24*time.Hour)); err != nil || m.Seq() != 31 {
		t.Fatalf("a newer list: %v, seq %d", err, m.Seq())
	}
}

// A stored list that is older than an expired list of the build is not brought into use.
func TestAStoredListBelowTheFloorIsNotUsed(t *testing.T) {
	kv := newMemKV()
	now := testNow
	m := clockManager(t, kv, nil, &now)
	if err := m.Offer(sealTerm(t, 15, 24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := clockManager(t, kv, sealTerm(t, 30, -time.Hour), &now).Seq(); got != 0 {
		t.Fatalf("seq %d is in use below the floor", got)
	}
}
