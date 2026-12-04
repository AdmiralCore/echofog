package app

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type ringRig struct {
	t     *testing.T
	r     *Ring
	mu    sync.Mutex
	sent  []*chatpb.CallSignal
	seen  []CallEvent
	waits chan chan time.Time
	now   time.Time
	who   string
}

var (
	friend = [32]byte{1}
	asking = [32]byte{2} // a contact that is not mutual yet
	barred = [32]byte{3}
)

func newRingRig(t *testing.T) *ringRig {
	g := &ringRig{t: t, waits: make(chan chan time.Time), now: time.Unix(1_800_000_000, 0)}
	g.r = NewRing(RingConfig{
		Send: func(_ [32]byte, c *chatpb.CallSignal) error {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.sent = append(g.sent, c)
			return nil
		},
		Coordinator: [32]byte{9},
		Now:         func() time.Time { return g.now },
		After: func(time.Duration) <-chan time.Time {
			c := make(chan time.Time)
			g.waits <- c
			return c
		},
		Mutual:  func(n [32]byte) bool { return n == friend },
		Blocked: func(n [32]byte) bool { return n == barred },
	})
	g.r.SetWho(func() string { return g.who })
	g.r.Subscribe(func(e CallEvent) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.seen = append(g.seen, e)
	})
	t.Cleanup(g.r.Close)
	return g
}

func (g *ringRig) states() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var s []string
	for _, e := range g.seen {
		s = append(s, string(e.State))
	}
	return strings.Join(s, ",")
}

func (g *ringRig) kinds() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var s []string
	for _, c := range g.sent {
		s = append(s, strings.ToLower(strings.TrimPrefix(c.GetKind().String(), "CALL_KIND_")))
	}
	return strings.Join(s, ",")
}

func signal(id string, k chatpb.CallKind) *chatpb.CallSignal {
	return &chatpb.CallSignal{CallId: id, Kind: k, Coordinator: make([]byte, 32)}
}

func TestACallRingsWhileItIsFreshAndOnlyOnce(t *testing.T) {
	g := newRingRig(t)
	for range 15 {
		g.r.Handle(friend, signal("call_a", chatpb.CallKind_CALL_KIND_INVITE), g.now.Add(-60*time.Second))
	}
	if got := g.states(); got != "incoming" {
		t.Fatalf("fifteen repeats: %q", got)
	}
	if got := g.kinds(); !strings.HasPrefix(got, "ringing") {
		t.Fatalf("answered %q", got)
	}
}

func TestAnOldCallOrOneWithoutAStampIsAMissedOne(t *testing.T) {
	g := newRingRig(t)
	g.r.Handle(friend, signal("call_old", chatpb.CallKind_CALL_KIND_INVITE), g.now.Add(-70*time.Second))
	g.r.Handle(friend, signal("call_bare", chatpb.CallKind_CALL_KIND_INVITE), time.Time{})
	g.r.Handle(friend, signal("call_old", chatpb.CallKind_CALL_KIND_INVITE), g.now.Add(-70*time.Second))
	if got := g.states(); got != "missed,missed" || g.kinds() != "" {
		t.Fatalf("%q, answered %q", got, g.kinds())
	}
}

func TestOnlyAMutualContactRings(t *testing.T) {
	g := newRingRig(t)
	g.who = "everyone"
	g.r.Handle(asking, signal("call_p", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	g.r.Handle(barred, signal("call_b", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	if got := g.states(); got != "missed" || g.kinds() != "" {
		t.Fatalf("a preliminary and a blocked caller: %q, answered %q", got, g.kinds())
	}
	g.who = "nobody"
	g.r.Handle(friend, signal("call_n", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	if got := g.states(); got != "missed,missed" || g.kinds() != "" {
		t.Fatalf("with nobody: %q, answered %q", got, g.kinds())
	}
}

func TestACancelStopsTheRinging(t *testing.T) {
	g := newRingRig(t)
	g.r.Handle(friend, signal("call_c", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	g.r.Handle(asking, signal("call_c", chatpb.CallKind_CALL_KIND_CANCEL), g.now)
	if got := g.states(); got != "incoming" {
		t.Fatalf("a cancel of somebody else: %q", got)
	}
	g.r.Handle(friend, signal("call_c", chatpb.CallKind_CALL_KIND_CANCEL), g.now)
	g.r.Handle(friend, signal("call_c", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	if got := g.states(); got != "incoming,missed" {
		t.Fatalf("%q", got)
	}
	if _, err := g.r.Accept("call_c"); err == nil {
		t.Fatal("a cancelled call was accepted")
	}
}

func TestTheCallerRepeatsUntilItRings(t *testing.T) {
	g := newRingRig(t)
	id, err := g.r.Start(friend)
	if err != nil {
		t.Fatal(err)
	}
	tick := <-g.waits
	tick <- g.now
	tick = <-g.waits
	if got := g.kinds(); got != "invite,invite" || g.sent[0].GetCallId() != id || g.sent[1].GetCallId() != id || g.sent[0].GetCoordinator()[0] != 9 {
		t.Fatalf("%q", got)
	}
	g.r.Handle(friend, signal(id, chatpb.CallKind_CALL_KIND_RINGING), g.now)
	tick <- g.now
	<-g.waits
	if got := g.kinds(); got != "invite,invite" || g.states() != "ringing" {
		t.Fatalf("after it rings: %q, %q", got, g.states())
	}
	g.r.HangUp(id)
	if got := g.kinds(); got != "invite,invite,cancel" {
		t.Fatalf("hung up: %q", got)
	}
}

func TestTheCallerGivesUpAfter45Seconds(t *testing.T) {
	g := newRingRig(t)
	if _, err := g.r.Start(friend); err != nil {
		t.Fatal(err)
	}
	for range 15 {
		(<-g.waits) <- g.now
	}
	deadline := time.Now().Add(5 * time.Second)
	for g.states() != "unanswered" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if got := g.kinds(); got != strings.Repeat("invite,", 15)+"cancel" || g.states() != "unanswered" {
		t.Fatalf("%q, %q", got, g.states())
	}
}

// A call is joined only by the secret of a call in the form of the protocol and a coordinator that
// is a device ID.
func TestJoinRefusesACallOutOfForm(t *testing.T) {
	for _, c := range []struct{ id, coordinator string }{
		{"", ""}, {"a b", ""}, {"звонок", ""}, {strings.Repeat("a", 129), ""},
		{"call_ok", "abc"}, {"call_ok", strings.Repeat("g", 64)},
	} {
		if err := checkCall(c.id, c.coordinator); err == nil {
			t.Errorf("call %q of %q taken", c.id, c.coordinator)
		}
	}
	for _, c := range []struct{ id, coordinator string }{{"call_ok", ""}, {"d1." + strings.Repeat("0", 64), strings.Repeat("ab", 32)}} {
		if err := checkCall(c.id, c.coordinator); err != nil {
			t.Errorf("call %q: %v", c.id, err)
		}
	}
}

func TestTheSameCallOverTheSessionAndOutOfTheMailboxRingsOnce(t *testing.T) {
	g := newRingRig(t)
	invite := signal("call_both", chatpb.CallKind_CALL_KIND_INVITE)
	g.r.Handle(friend, invite, g.now)                     // over the session
	g.r.Handle(friend, invite, g.now.Add(-5*time.Second)) // out of the mailbox
	g.r.Handle(friend, invite, time.Time{})
	if got := g.states(); got != "incoming" {
		t.Fatalf("%q", got)
	}
}

// stranger is the n-th account nobody here knows.
func stranger(n int) [32]byte { return [32]byte{0xee, byte(n), byte(n >> 8)} }

// Whatever strangers send, the call of a friend still rings and ours is still ours.
func TestStrangersPushOutNeitherTheCallOfAFriendNorOurs(t *testing.T) {
	g := newRingRig(t)
	g.who = "everyone"
	g.r.Handle(friend, signal("call_f", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	ours, err := g.r.Start(friend)
	if err != nil {
		t.Fatal(err)
	}
	<-g.waits
	for n := range 600 {
		if n%50 == 49 {
			g.now = g.now.Add(61 * time.Second) // so that all of them are heard, not only those of one minute
		}
		g.r.Handle(stranger(n), signal(fmt.Sprint("call_s", n), chatpb.CallKind_CALL_KIND_INVITE), g.now)
		g.r.Handle(stranger(n), signal(fmt.Sprint("call_c", n), chatpb.CallKind_CALL_KIND_CANCEL), g.now)
	}
	if _, err := g.r.Accept("call_f"); err != nil {
		t.Fatalf("the call of the friend: %v", err)
	}
	g.r.HangUp(ours)
	if got := g.kinds(); !strings.HasSuffix(got, "cancel") {
		t.Fatalf("our call was forgotten: %q", got)
	}
}

// A stranger leaves one missed call a minute, and a cancel of a call nobody heard of leaves none.
func TestAStrangerIsHeardOnceAMinute(t *testing.T) {
	g := newRingRig(t)
	g.who = "everyone"
	g.r.Handle(asking, signal("call_lone", chatpb.CallKind_CALL_KIND_CANCEL), g.now)
	for n := range 5 {
		g.r.Handle(asking, signal(fmt.Sprint("call_", n), chatpb.CallKind_CALL_KIND_INVITE), g.now)
	}
	if got := g.states(); got != "missed" {
		t.Fatalf("five calls and a lone cancel: %q", got)
	}
	g.now = g.now.Add(61 * time.Second)
	g.r.Handle(asking, signal("call_later", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	if got := g.states(); got != "missed,missed" {
		t.Fatalf("a minute later: %q", got)
	}
}

// With calls of contacts only (the default) or of nobody, a stranger is counted and nothing else.
func TestWithContactsOnlyAStrangerIsOnlyCounted(t *testing.T) {
	g := newRingRig(t)
	for n, who := range []string{"", "contacts", "nobody"} {
		g.who = who
		g.r.Handle(stranger(n), signal(fmt.Sprint("call_", n), chatpb.CallKind_CALL_KIND_INVITE), g.now)
		g.r.Handle(stranger(n), signal(fmt.Sprint("call_", n), chatpb.CallKind_CALL_KIND_CANCEL), g.now)
	}
	if g.states() != "" || g.kinds() != "" {
		t.Fatalf("%q, answered %q", g.states(), g.kinds())
	}
	c, ok := any(g.r).(interface{ Strangers() uint64 })
	if !ok || c.Strangers() != 3 {
		t.Fatal("the calls of strangers are not counted")
	}
}
