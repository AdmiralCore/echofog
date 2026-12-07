package node

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/relay"
)

// The meeting secret of an account is made once, kept in the node's store and replaced after 30 days.
func TestMeetSecretIsKeptAndReplacedAfterThirtyDays(t *testing.T) {
	t.Parallel()
	r := reachTestRuntime(t)
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) []byte {
		t.Helper()
		s, err := meetSecretIn(r.reach.store.kv, start.Add(d))
		if err != nil {
			t.Fatal(err)
		}
		if len(s) != 16 {
			t.Fatalf("a meeting secret of %d bytes", len(s))
		}
		return s
	}
	first := at(0)
	if !bytes.Equal(at(30*24*time.Hour-time.Second), first) {
		t.Fatal("the secret changed before 30 days")
	}
	second := at(30 * 24 * time.Hour)
	if bytes.Equal(second, first) {
		t.Fatal("the secret did not change after 30 days")
	}
	if !bytes.Equal(at(31*24*time.Hour), second) {
		t.Fatal("the new secret was not kept")
	}
}

// Tomorrow's ID of the meeting secret is registered in the last ten minutes of a UTC day, and the
// node answers it then and after midnight.
func TestMeetIDOfTomorrowInTheLastTenMinutes(t *testing.T) {
	t.Parallel()
	meet := bytes.Repeat([]byte{3}, 16)
	late := time.Date(2026, 12, 4, 23, 55, 0, 0, time.UTC)
	early := time.Date(2026, 12, 4, 23, 45, 0, 0, time.UTC)
	today := punch.RendezvousID(meet, punch.Day(late))
	tomorrow := punch.RendezvousID(meet, punch.Day(late)+1)
	has := func(ids [][32]byte, id [32]byte) bool {
		for _, v := range ids {
			if v == id {
				return true
			}
		}
		return false
	}
	for _, reachOnly := range []bool{true, false} {
		set := registrationSet(nil, meet, reachOnly, late)
		if !has(set.Today, today) || !has(set.Tomorrow, tomorrow) {
			t.Fatalf("reach only %v at 23:55: today %v, tomorrow %v", reachOnly, has(set.Today, today), has(set.Tomorrow, tomorrow))
		}
		set = registrationSet(nil, meet, reachOnly, early)
		if !has(set.Today, today) || has(set.Tomorrow, tomorrow) {
			t.Fatalf("reach only %v at 23:45: today %v, tomorrow %v", reachOnly, has(set.Today, today), has(set.Tomorrow, tomorrow))
		}
	}
	for _, now := range []time.Time{late, late.Add(6 * time.Minute)} {
		if !ownMeeting(meet, tomorrow[:], now) {
			t.Fatalf("tomorrow's ID is not answered at %s", now.Format("15:04"))
		}
	}
	if ownMeeting(bytes.Repeat([]byte{4}, 16), today[:], late) {
		t.Fatal("an ID of another secret is answered")
	}
}

// The meeting ID takes its place beside the passes, within the bound of one registration.
func TestMeetIDKeepsAPlaceAmongThePasses(t *testing.T) {
	t.Parallel()
	var secrets [][]byte
	for i := 0; i < 200; i++ {
		secrets = append(secrets, bytes.Repeat([]byte{byte(i), 1}, 8))
	}
	meet := bytes.Repeat([]byte{200}, 16)
	now := time.Date(2026, 12, 4, 23, 55, 0, 0, time.UTC)
	set := registrationSet(secrets, meet, true, now)
	if len(set.Today)+len(set.Tomorrow) > relay.MaxRegisterIDs || len(set.Today) == 0 || set.Today[0] != punch.RendezvousID(meet, punch.Day(now)) {
		t.Fatalf("%d today and %d tomorrow", len(set.Today), len(set.Tomorrow))
	}
}

// Every contact holds the meeting secret: one caller has one circuit on it at a time, and all of
// them together a bounded number.
func TestMeetCircuitsOnePerCallerAndBoundedPerSecret(t *testing.T) {
	t.Parallel()
	c := newRelayClient(nil)
	id := [32]byte{1}
	source := func(n int) []byte { return bytes.Repeat([]byte{byte(n)}, 32) }
	ok, shaken, closed := c.takeMeet(id, source(1))
	if !ok {
		t.Fatal("the first circuit")
	}
	shaken()
	if ok, _, _ := c.takeMeet(id, source(1)); ok {
		t.Fatal("a second circuit of one caller")
	}
	if ok, shaken, _ := c.takeMeet(id, source(2)); !ok {
		t.Fatal("another caller is kept out")
	} else {
		shaken()
	}
	closed()
	closed()
	if ok, shaken, _ := c.takeMeet(id, source(1)); !ok {
		t.Fatal("a closed circuit frees the place of its caller")
	} else {
		shaken()
	}
	for n := 3; n <= maxMeetCircuits; n++ {
		ok, shaken, _ := c.takeMeet(id, source(n))
		if !ok {
			t.Fatalf("caller %d of %d", n, maxMeetCircuits)
		}
		shaken()
	}
	if ok, _, _ := c.takeMeet([32]byte{2}, source(100)); ok {
		t.Fatal("more circuits on one secret than its bound")
	}
}
