package app_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// gTimers are the profile timers of a world: they run on its clock, when the test lets time pass.
type gTimers struct {
	mu   sync.Mutex
	clk  *gclock
	list []*gTimer
}

type gTimer struct {
	at   int64
	run  func()
	gone bool
}

func (t *gTimers) after(d time.Duration, f func()) func() {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := &gTimer{at: t.clk.off.Load() + int64(d), run: f}
	t.list = append(t.list, e)
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		e.gone = true
	}
}

func (t *gTimers) due(until int64) *gTimer {
	t.mu.Lock()
	defer t.mu.Unlock()
	var next *gTimer
	for _, e := range t.list {
		if !e.gone && e.at <= until && (next == nil || e.at < next.at) {
			next = e
		}
	}
	if next != nil {
		next.gone = true
	}
	return next
}

// pass lets d go by: every timer that comes due runs at its time, and the letters are delivered.
func (w *gWorld) pass(d time.Duration) {
	w.t.Helper()
	w.drain()
	until := w.clk.off.Load() + int64(d)
	for e := w.timers.due(until); e != nil; e = w.timers.due(until) {
		w.clk.off.Store(max(w.clk.off.Load(), e.at))
		e.run()
		w.drain()
	}
	w.clk.off.Store(until)
	w.drain()
}

// published lets the changes of a profile go out.
func (w *gWorld) published() {
	w.t.Helper()
	w.pass(31 * time.Second)
}

// record is the ID of the profile record of node n in the space, as its own log has it; "": none.
func record(n *gNode, id string) string {
	p, _ := n.eng.Log().MemberProfile(convlog.Group(id), types.PeerPubKeyToID(types.PeerPublicKey(n.pub)))
	return p.ID
}

// A name and then a picture five seconds later: the others see both within a minute, in one record.
func TestANameAndAPictureSetTogetherArriveWithinAMinute(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	w.pass(5 * time.Second)
	if err := alice.app.SetOwnProfile(ctx, "Аня", profileJPEG); err != nil {
		t.Fatal(err)
	}
	w.pass(55 * time.Second)
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Аня" || len(m.Avatar) != len(profileJPEG) {
		t.Fatalf("after a minute bob sees %q with %d bytes of picture", m.Name, len(m.Avatar))
	}
}

// A change that comes after a record went out goes by itself at the tenth minute of that record.
func TestAChangeAfterARecordGoesAtTheTenthMinute(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	w.pass(30 * time.Second) // the record goes out now
	if record(alice, id) == "" {
		t.Fatal("no record thirty seconds after the change")
	}
	w.pass(2 * time.Minute)
	if err := alice.app.SetOwnProfile(ctx, "Анна", nil); err != nil {
		t.Fatal(err)
	}
	w.pass(7*time.Minute + 50*time.Second) // 9:50 after the record
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Аня" {
		t.Fatalf("before the tenth minute bob sees %q, want Аня", m.Name)
	}
	w.pass(40 * time.Second) // 10:30 after the record
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Анна" {
		t.Fatalf("ten and a half minutes after the record bob sees %q, want Анна", m.Name)
	}
}

// Ten changes in ten seconds make one record, with the last value.
func TestTenChangesInTenSecondsMakeOneRecord(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for _, name := range []string{"а", "б", "в", "г", "д", "е", "ж", "з", "и", "к"} {
		if err := alice.app.SetOwnProfile(ctx, name, nil); err != nil {
			t.Fatal(err)
		}
		w.pass(time.Second)
	}
	if got := record(alice, id); got != "" {
		t.Fatal("a record went out while the changes were still coming")
	}
	w.pass(50 * time.Second)
	first := record(alice, id)
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "к" || first == "" {
		t.Fatalf("after a minute bob sees %q, want the last value", m.Name)
	}
	w.pass(30 * time.Minute)
	alice.app.MaintainProfiles(ctx)
	w.drain()
	if record(alice, id) != first {
		t.Fatal("a second record followed")
	}
}

// A change taken back before it went out writes nothing, and the start's repeat of the same value
// does not cut the gathering short.
func TestTheGatheringIsNotCutShort(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	set := func(name string) {
		t.Helper()
		if err := alice.app.SetOwnProfile(ctx, name, nil); err != nil {
			t.Fatal(err)
		}
		w.pass(time.Second)
	}
	set("Аня")
	set("Аня")
	alice.app.MaintainProfiles(ctx)
	w.drain()
	if record(alice, id) != "" {
		t.Fatal("the record went out before the end of the gathering")
	}
	w.pass(time.Minute)
	first := record(alice, id)
	w.pass(11 * time.Minute)
	set("Анна")
	set("Аня")
	w.pass(time.Minute)
	if record(alice, id) != first {
		t.Fatal("a record was written for a change that was taken back")
	}
	if m := memberNamed(t, bob, id, alice.nodeHex()); m.Name != "Аня" {
		t.Fatalf("bob sees %q", m.Name)
	}
}
