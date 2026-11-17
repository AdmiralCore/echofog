package stage

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)

// peer makes a well-formed call peer (43 characters).
func peer(i int) string {
	var b [32]byte
	b[0], b[1] = byte(i), byte(i>>8)
	b[31] = 0x5a
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func peers(from, to int) []string {
	var out []string
	for i := from; i < to; i++ {
		out = append(out, peer(i))
	}
	return out
}

var (
	starter = Sender{ID: "aa", Role: RoleStarter}
	modA    = Sender{ID: "bb", Role: RoleModerator}
	modB    = Sender{ID: "cc", Role: RoleModerator}
)

func apply(s *State, from Sender, n uint32, m uint8, sp []string, now time.Time) Verdict {
	return s.Apply(from, Roster{N: n, M: m, Sp: sp}, Context{}, now)
}

// ---- the wire (R10) -----------------------------------------------------------------------------------------------

func TestParseStageIsStrict(t *testing.T) {
	good := fmt.Sprintf(`{"n":3,"m":1,"sp":["%s","%s"]}`, peer(1), peer(2))
	r, ok := ParseStage(json.RawMessage(good))
	if !ok || r.N != 3 || r.M != 1 || len(r.Sp) != 2 {
		t.Fatalf("a good roster was refused: %+v %v", r, ok)
	}
	long := make([]string, 17)
	for i := range long {
		long[i] = `"` + peer(i+1) + `"`
	}
	for name, raw := range map[string]string{
		"epoch zero":        fmt.Sprintf(`{"n":0,"m":1,"sp":["%s"]}`, peer(1)),
		"epoch too big":     fmt.Sprintf(`{"n":%d,"m":1,"sp":[]}`, int64(MaxEpoch)+1),
		"epoch negative":    `{"n":-1,"m":1,"sp":[]}`,
		"mode two":          `{"n":1,"m":2,"sp":[]}`,
		"seventeen":         `{"n":1,"m":1,"sp":[` + strings.Join(long, ",") + `]}`,
		"duplicate":         fmt.Sprintf(`{"n":1,"m":1,"sp":["%s","%s"]}`, peer(1), peer(1)),
		"short peer":        `{"n":1,"m":1,"sp":["abc"]}`,
		"not base64":        `{"n":1,"m":1,"sp":["` + strings.Repeat("!", 43) + `"]}`,
		"unknown member":    fmt.Sprintf(`{"n":1,"m":1,"sp":["%s"],"x":1}`, peer(1)),
		"upper-case member": fmt.Sprintf(`{"N":1,"m":1,"sp":["%s"]}`, peer(1)),
		"no sp":             `{"n":1,"m":1}`,
		"sp not a list":     `{"n":1,"m":1,"sp":"x"}`,
		"epoch a string":    `{"n":"1","m":1,"sp":[]}`,
		"fraction":          `{"n":1.5,"m":1,"sp":[]}`,
		"not an object":     `[1]`,
	} {
		if _, ok := ParseStage(json.RawMessage(raw)); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseGiveTakeAndHand(t *testing.T) {
	p, n, ok := ParseGiveTake(json.RawMessage(fmt.Sprintf(`{"p":"%s","n":4}`, peer(7))))
	if !ok || p != peer(7) || n != 4 {
		t.Fatalf("give: %q %d %v", p, n, ok)
	}
	for _, raw := range []string{`{"p":"x","n":4}`, fmt.Sprintf(`{"p":"%s"}`, peer(7)), fmt.Sprintf(`{"p":"%s","n":-1}`, peer(7)),
		fmt.Sprintf(`{"p":"%s","n":1,"z":0}`, peer(7)), fmt.Sprintf(`{"P":"%s","n":1}`, peer(7))} {
		if _, _, ok := ParseGiveTake(json.RawMessage(raw)); ok {
			t.Errorf("give %s accepted", raw)
		}
	}
	if up, ok := ParseHand(json.RawMessage(`{"u":1}`)); !ok || !up {
		t.Fatal("hand up")
	}
	if up, ok := ParseHand(json.RawMessage(`{"u":0}`)); !ok || up {
		t.Fatal("hand down")
	}
	for _, raw := range []string{`{"u":2}`, `{"u":true}`, `{}`, `{"u":1,"x":1}`, `{"U":1}`} {
		if _, ok := ParseHand(json.RawMessage(raw)); ok {
			t.Errorf("hand %s accepted", raw)
		}
	}
}

// the roster hash and encoding are pinned: they go to vectors/stage.json
func TestRosterHashIsCanonicalAndPinned(t *testing.T) {
	a := Roster{N: 5, M: 1, Sp: []string{peer(2), peer(1)}}
	b := Roster{N: 5, M: 1, Sp: []string{peer(1), peer(2)}}
	if a.Hash() == "" || len(a.Hash()) != 11 || a.Hash() != b.Hash() {
		t.Fatalf("the hash depends on the order of speakers: %q %q", a.Hash(), b.Hash())
	}
	if a.Hash() == (Roster{N: 6, M: 1, Sp: a.Sp}).Hash() || a.Hash() == (Roster{N: 5, M: 0, Sp: a.Sp}).Hash() {
		t.Fatal("the hash ignores the epoch or the mode")
	}
	const pinned = "zv4LyVKgNA0"
	if got := a.Hash(); got != pinned {
		t.Fatalf("hash %q, pinned %q", got, pinned)
	}
	e := EncodeStage(a)
	back, ok := ParseStage(e)
	if !ok || back.Hash() != a.Hash() {
		t.Fatalf("round trip: %s %+v %v", e, back, ok)
	}
	// 16 speakers must stay inside the size of a stage message (1024 bytes with the frame)
	if len(EncodeStage(Roster{N: MaxEpoch, M: 1, Sp: peers(1, 17)})) > 800 {
		t.Fatal("a roster of 16 speakers is too big")
	}
}

// ---- the epoch (R8, R9, R33, S-3) ---------------------------------------------------------------------------------

func TestEpochMustGrowAndEqualIsTheFirstSeen(t *testing.T) {
	s := New()
	if apply(s, starter, 2, 1, peers(1, 3), t0) != Applied {
		t.Fatal("first roster not applied")
	}
	if apply(s, starter, 1, 1, peers(5, 6), t0.Add(time.Second)) != Dropped || s.Held().N != 2 {
		t.Fatal("an older epoch was applied (R8)")
	}
	if apply(s, starter, 2, 0, nil, t0.Add(2*time.Second)) != Dropped || s.Held().M != 1 {
		t.Fatal("an equal epoch from the same issuer replaced the first seen (R9)")
	}
	if apply(s, starter, 3, 0, nil, t0.Add(3*time.Second)) != Applied || s.Held().M != 0 {
		t.Fatal("a higher epoch was not applied")
	}
}

func TestAModeratorCannotFreezeTheEpoch(t *testing.T) {
	s := New()
	// from nothing a moderator may reach at most 64; a huge epoch is not applied at all
	if apply(s, modA, MaxEpoch, 1, peers(1, 2), t0) != Dropped {
		t.Fatal("a moderator froze the epoch at 2^31-1 (R33)")
	}
	if apply(s, modA, 65, 1, peers(1, 2), t0.Add(time.Second)) != Dropped {
		t.Fatal("a moderator from nothing went past 64")
	}
	if apply(s, modA, 64, 1, peers(1, 2), t0.Add(2*time.Second)) != Applied {
		t.Fatal("a moderator could not reach 64 from nothing")
	}
	// then at most 16 a step
	if apply(s, modA, 81, 1, peers(1, 2), t0.Add(3*time.Second)) != Dropped {
		t.Fatal("a moderator stepped by more than 16")
	}
	if apply(s, modA, 80, 1, peers(1, 2), t0.Add(4*time.Second)) != Applied {
		t.Fatal("a moderator could not step by 16")
	}
	// and the starter always steps over
	if apply(s, starter, 5000, 1, peers(3, 4), t0.Add(5*time.Second)) != Applied || s.Held().N != 5000 {
		t.Fatal("the starter could not step over a moderator's epoch")
	}
}

func TestAModeratorNeverChangesTheStartersRosterAtTheSameEpoch(t *testing.T) {
	s := New()
	apply(s, starter, 7, 1, peers(1, 3), t0)
	if apply(s, modA, 7, 1, peers(9, 10), t0.Add(time.Second)) != Dropped || len(s.Held().Sp) != 2 {
		t.Fatal("a moderator replaced the starter's roster of the same epoch")
	}
}

// S-6: two rosters of the same epoch end on one roster whatever the order of arrival (R18, R36)
func TestEqualEpochIsOrderedByThePrecedenceOfTheIssuer(t *testing.T) {
	rosA := peers(1, 3)
	rosB := peers(5, 7)
	// order 1: the lower precedence first, then the higher replaces it
	s1 := New()
	if apply(s1, modB, 10, 1, rosB, t0) != Applied {
		t.Fatal("moderator roster")
	}
	if apply(s1, modA, 10, 1, rosA, t0.Add(time.Second)) != Replaced {
		t.Fatal("the issuer of the smaller account ID did not replace (R36)")
	}
	// order 2: the other way round gives the same roster
	s2 := New()
	apply(s2, modA, 10, 1, rosA, t0)
	if apply(s2, modB, 10, 1, rosB, t0.Add(time.Second)) != Dropped {
		t.Fatal("a roster of a lower precedence replaced a higher one")
	}
	if s1.Held().Hash() != s2.Held().Hash() {
		t.Fatal("two orders of arrival ended on two rosters (R18)")
	}
	// the starter beats a moderator of the same epoch
	s3 := New()
	apply(s3, modA, 10, 1, rosA, t0)
	if apply(s3, starter, 10, 1, rosB, t0.Add(time.Second)) != Replaced {
		t.Fatal("the starter did not replace a moderator's roster of the same epoch")
	}
}

func TestARosterThatNamesAHostPeerIsDropped(t *testing.T) {
	s := New()
	hp := peer(9)
	if s.Apply(starter, Roster{N: 1, M: 1, Sp: []string{peer(1), hp}}, Context{HostPeers: []string{hp}}, t0) != Dropped {
		t.Fatal("a roster that names a host's peer was applied")
	}
}

// M5: three changes in 10 s with the three repeats of the removal: all three changes are applied
func TestRepeatsOfARemovalAreNotCountedInTheRate(t *testing.T) {
	s := New()
	now := t0
	for n := uint32(1); n <= 3; n++ {
		sp := peers(1, int(n)+1)
		if apply(s, starter, n, 1, sp, now) != Applied {
			t.Fatalf("change %d was not applied (R52)", n)
		}
		for i := 0; i < 2; i++ { // the two repeats of the same roster
			apply(s, starter, n, 1, sp, now.Add(time.Duration(i+1)*500*time.Millisecond))
		}
		now = now.Add(2 * time.Second)
	}
	if s.Held().N != 3 {
		t.Fatalf("held epoch %d, want 3", s.Held().N)
	}
}

func TestStageRateIsFivePerTenSecondsPerSenderForNewEpochs(t *testing.T) {
	s := New()
	applied := 0
	for n := uint32(1); n <= 10; n++ {
		if apply(s, starter, n, 1, nil, t0) == Applied {
			applied++
		}
	}
	if applied != 5 {
		t.Fatalf("applied %d new epochs in one instant, want 5", applied)
	}
	if apply(s, starter, 11, 1, nil, t0.Add(11*time.Second)) != Applied {
		t.Fatal("the counter is a ban, not a window")
	}
}

func TestResetForgetsTheRoster(t *testing.T) {
	s := New()
	apply(s, starter, 3, 1, peers(1, 3), t0)
	s.Reset()
	if s.Held().N != 0 || s.InStage() {
		t.Fatal("reset left a roster")
	}
}

// ---- the judge (R1, R17, R19, R20, R46, R54) ----------------------------------------------------------------------

func TestInStageOnlyTheSpeakersAndTheHostsAreHeard(t *testing.T) {
	s := New()
	apply(s, starter, 1, 1, []string{peer(1)}, t0)
	if !s.Allow(peer(1), false, true, t0) {
		t.Fatal("a speaker is not heard")
	}
	if s.Allow(peer(2), false, true, t0) {
		t.Fatal("a listener is heard (R1)")
	}
	if !s.Allow(peer(3), true, true, t0) {
		t.Fatal("a host's peer is not heard")
	}
	apply(s, starter, 2, 0, nil, t0.Add(time.Second))
	if !s.Allow(peer(2), false, true, t0.Add(time.Second)) {
		t.Fatal("open: everybody is heard")
	}
}

// R17: the host left: the roster stands, nothing falls back to open by itself, however long
func TestTheRosterStandsWhenNoHostIsInTheCall(t *testing.T) {
	s := New()
	s.Enter(t0)
	apply(s, starter, 1, 1, []string{peer(1)}, t0)
	for _, later := range []time.Duration{time.Minute, time.Hour, 24 * time.Hour} {
		if s.Allow(peer(2), false, false, t0.Add(later)) {
			t.Fatalf("a listener was heard %v after the host left (R17)", later)
		}
		if !s.Allow(peer(1), false, false, t0.Add(later)) {
			t.Fatal("a speaker lost the word when the host left")
		}
	}
}

// R19/R20/R46/R54: a late entry: the voice of non-hosts is dropped for at most 3 s while no host was heard; no buffer
func TestLateEntryDropsNonHostsForThreeSecondsAndThenPlaysByWhatItHolds(t *testing.T) {
	s := New()
	s.Enter(t0)
	if s.Allow(peer(2), false, true, t0.Add(time.Second)) {
		t.Fatal("a listener speaking at the moment of entry was played (R19)")
	}
	if !s.Allow(peer(3), true, true, t0.Add(time.Second)) {
		t.Fatal("a host was dropped in the hold")
	}
	if !s.Allow(peer(2), false, true, t0.Add(4*time.Second)) {
		t.Fatal("after 3 s with no host heard the node must play as open (the stated boundary)")
	}
	// with no host in the call there is nothing to wait for
	s2 := New()
	s2.Enter(t0)
	if !s2.Allow(peer(2), false, false, t0.Add(time.Second)) {
		t.Fatal("a call with no host in it was held")
	}
	// the first host announcement ends the hold; a listener is then not played
	s3 := New()
	s3.Enter(t0)
	apply(s3, starter, 1, 1, []string{peer(1)}, t0.Add(500*time.Millisecond))
	if s3.Allow(peer(2), false, true, t0.Add(time.Minute)) {
		t.Fatal("a listener is heard after the first stage")
	}
}

func TestKnownStageModeClosesWithoutALimitUntilTheRosterComes(t *testing.T) {
	s := New()
	s.Enter(t0)
	s.NoteSM(1)
	if !s.InStage() {
		t.Fatal("sm=1 did not put the node in stage")
	}
	for _, d := range []time.Duration{time.Second, 10 * time.Second, time.Hour} {
		if s.Allow(peer(2), false, true, t0.Add(d)) {
			t.Fatalf("a non-host was heard %v after sm=1 with no roster (R20)", d)
		}
	}
	if !s.Allow(peer(3), true, true, t0.Add(time.Hour)) {
		t.Fatal("a host's peer was cut")
	}
	apply(s, starter, 1, 1, []string{peer(2)}, t0.Add(time.Hour))
	if !s.Allow(peer(2), false, true, t0.Add(time.Hour)) {
		t.Fatal("the named speaker is not heard once the roster is held")
	}
}

// the hold buffers nothing: the type has no queue
func TestTheHoldKeepsNoMemory(t *testing.T) {
	s := New()
	s.Enter(t0)
	for i := 0; i < 5000; i++ {
		s.Allow(peer(i), false, true, t0.Add(time.Second))
	}
	if n := s.memory(); n > 64 {
		t.Fatalf("the judge holds %d items after 5000 units of listeners (R54)", n)
	}
}

// ---- the hands (R11, R12) -----------------------------------------------------------------------------------------

func TestHandsAreBoundedAndExpire(t *testing.T) {
	h := NewHands()
	for i := 0; i < 40; i++ {
		h.Raise(peer(i), t0.Add(time.Duration(i)*time.Millisecond))
	}
	if h.Len(t0.Add(time.Second)) != MaxHands {
		t.Fatalf("hands %d, want %d (R12)", h.Len(t0.Add(time.Second)), MaxHands)
	}
	if h.Raise(peer(99), t0.Add(time.Second)) {
		t.Fatal("a 33rd hand was accepted")
	}
	if !h.Has(peer(0), t0.Add(time.Second)) || h.Has(peer(35), t0.Add(time.Second)) {
		t.Fatal("the first 32 are kept and the rest dropped")
	}
	if got := h.Order(t0.Add(time.Second)); got[0] != peer(0) || got[31] != peer(31) {
		t.Fatal("the order of the queue is the order of arrival")
	}
	h.Lower(peer(0))
	if h.Has(peer(0), t0.Add(time.Second)) {
		t.Fatal("a hand lowered is still up")
	}
	if h.Len(t0.Add(HandTTL+time.Second)) != 0 {
		t.Fatal("hands did not expire after 180 s")
	}
	if !h.Raise(peer(99), t0.Add(HandTTL+time.Second)) {
		t.Fatal("the set is not usable after expiry")
	}
}

func TestLimiterIsBoundedAndWindowed(t *testing.T) {
	l := NewLimiter()
	if !l.Allow("a", 1, 5*time.Second, t0) || l.Allow("a", 1, 5*time.Second, t0.Add(time.Second)) {
		t.Fatal("one per window")
	}
	if !l.Allow("a", 1, 5*time.Second, t0.Add(6*time.Second)) {
		t.Fatal("window did not pass")
	}
	for i := 0; i < 3*MaxCounters; i++ {
		l.Allow(fmt.Sprint("k", i), 1, time.Hour, t0)
	}
	if l.Size() > MaxCounters {
		t.Fatalf("counters %d, bound %d (R12)", l.Size(), MaxCounters)
	}
}

// review 12: a host that knows nothing yet announces "open"; it does not open a node that waits for the roster of a stage
func TestAnOpenAnnouncementDoesNotOpenANodeWaitingForTheRoster(t *testing.T) {
	s := New()
	s.NoteSM(1)
	s.NoteSM(0)
	if !s.InStage() {
		t.Fatal("an sm=0 from a host with no roster opened the node")
	}
	apply(s, starter, 1, 0, nil, t0)
	if s.InStage() {
		t.Fatal("a roster that closes the stage did not close it")
	}
}

// H1: Everyone is the cheap question of the judge: the call is open and no hold is running
func TestEveryoneIsTrueOnlyWhenNoHoldAndNoStage(t *testing.T) {
	s := New()
	if !s.Everyone(t0, true) {
		t.Fatal("a call that has not been entered is open to everyone")
	}
	s.Enter(t0)
	if s.Everyone(t0.Add(time.Second), true) {
		t.Fatal("the hold is running and Everyone is true")
	}
	if !s.Everyone(t0.Add(time.Second), false) {
		t.Fatal("no host in the call: nothing to wait for")
	}
	if !s.Everyone(t0.Add(4*time.Second), true) {
		t.Fatal("the hold is over")
	}
	s.NoteSM(1)
	if s.Everyone(t0.Add(time.Hour), true) {
		t.Fatal("a stage is not open to everyone")
	}
	s.Reset()
	apply(s, starter, 1, 0, nil, t0)
	if !s.Everyone(t0, true) {
		t.Fatal("an open roster is open to everyone")
	}
}

// R30: the hash is recomputed here by a second, independent reading of stage.md §4.3 (not the code under test)
func TestRosterHashMatchesAnIndependentReading(t *testing.T) {
	r := Roster{N: 5, M: 1, Sp: []string{peer(2), peer(1)}}
	var raw [][]byte
	for _, p := range r.Sp {
		b, _ := base64.RawURLEncoding.DecodeString(p)
		raw = append(raw, b)
	}
	if string(raw[0]) > string(raw[1]) {
		raw[0], raw[1] = raw[1], raw[0]
	}
	msg := []byte{0, 0, 0, 5, 1}
	msg = append(msg, raw[0]...)
	msg = append(msg, raw[1]...)
	sum := sha256.Sum256(msg)
	if got, want := r.Hash(), base64.RawURLEncoding.EncodeToString(sum[:8]); got != want {
		t.Fatalf("hash %q, independent reading %q", got, want)
	}
}
