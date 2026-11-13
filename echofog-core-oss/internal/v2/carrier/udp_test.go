package carrier

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// markUDP drives a tracker to a mark: the whole streak of UDP failures with TCP successes to two
// different peers. It returns how many times onMark fired.
func markUDP(u *UDPBlock, netID string) int {
	marks := 0
	for i := 0; i < UDPFailStreak; i++ {
		u.NoteFailure(netID)
	}
	u.NoteTCPSuccess(netID, "192.0.2.10")
	u.NoteTCPSuccess(netID, "192.0.2.11")
	if u.Blocked(netID) {
		marks++
	}
	return marks
}

// udpFails is the UDP failure streak of a network, for tests that have to wait for an outcome
// that is recorded behind the dial.
func udpFails(u *UDPBlock, netID string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	if st := u.nets[netID]; st != nil {
		return st.fails
	}
	return 0
}

// waitUDPFails waits until the streak of netID is want; a background attempt reports its outcome
// after Dial has already returned.
func waitUDPFails(t *testing.T, u *UDPBlock, netID string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := udpFails(u, netID); got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d UDP failures, want %d", udpFails(u, netID), want)
		}
		time.Sleep(time.Millisecond)
	}
}

// SURV-2 (wire.md §1 rule 5): six UDP carriers in a row that do not get through, while TCP reaches two different
// peers, mark the network for 24 h. One peer proves nothing: its UDP port may be closed.
func TestUDPBlockMarksAfterAStreakAndTwoPeers(t *testing.T) {
	clock := newFakeClock()
	var marked []string
	u := NewUDPBlock(clock, func(netID string) { marked = append(marked, netID) })

	for i := 0; i < UDPFailStreak; i++ {
		u.NoteFailure("n1")
	}
	u.NoteTCPSuccess("n1", "192.0.2.10")
	if u.Blocked("n1") {
		t.Fatal("one peer marked the network")
	}
	if len(marked) != 0 {
		t.Fatalf("onMark fired %d times before the second peer", len(marked))
	}
	u.NoteTCPSuccess("n1", "192.0.2.11")
	if !u.Blocked("n1") {
		t.Fatal("the streak and two peers did not mark the network")
	}
	if len(marked) != 1 || marked[0] != "n1" {
		t.Fatalf("onMark = %v, want one mark of n1", marked)
	}
	want := clock.Now().Add(UDPBlockTTL)
	if got := u.Until("n1"); !got.Equal(want) {
		t.Fatalf("Until = %v, want %v", got, want)
	}
	if u.Blocked("n2") {
		t.Fatal("the mark belongs to its own network")
	}
	if UDPBlockTTL != 24*time.Hour {
		t.Fatalf("UDPBlockTTL = %v, want 24 h", UDPBlockTTL)
	}
}

// A UDP success clears the mark; a flapping path does not re-mark at once (the cooldown), and a
// mark that is already there is neither extended nor announced again.
func TestUDPBlockClearsAndDoesNotFlap(t *testing.T) {
	clock := newFakeClock()
	marks := 0
	u := NewUDPBlock(clock, func(string) { marks++ })
	if markUDP(u, "n1") != 1 || marks != 1 {
		t.Fatalf("first mark: blocked %v, onMark %d", u.Blocked("n1"), marks)
	}
	until := u.Until("n1")

	// A failure on a marked network changes nothing: no extension, no second event.
	clock.Advance(time.Minute)
	u.NoteFailure("n1")
	if !u.Blocked("n1") || marks != 1 || !u.Until("n1").Equal(until) {
		t.Fatalf("a failure while marked flapped: blocked %v, until %v, marks %d", u.Blocked("n1"), u.Until("n1"), marks)
	}

	// UDP working once means the network does not cut it: the mark goes away.
	u.NoteUDPSuccess("n1")
	if u.Blocked("n1") {
		t.Fatal("a UDP success did not clear the mark")
	}

	// Inside the cooldown a whole fresh streak must not toggle the plan again.
	for i := 0; i < UDPFailStreak; i++ {
		u.NoteFailure("n1")
	}
	u.NoteTCPSuccess("n1", "192.0.2.10")
	u.NoteTCPSuccess("n1", "192.0.2.11")
	if u.Blocked("n1") || marks != 1 {
		t.Fatalf("re-marked inside the cooldown: blocked %v, marks %d", u.Blocked("n1"), marks)
	}

	clock.Advance(UDPBlockCooldown + time.Second)
	if markUDP(u, "n1") != 1 || marks != 2 {
		t.Fatalf("after the cooldown: blocked %v, marks %d, want a fresh mark", u.Blocked("n1"), marks)
	}

	clock.Advance(UDPBlockTTL - time.Minute)
	if !u.Blocked("n1") {
		t.Fatal("the mark ended before 24 h")
	}
	clock.Advance(2 * time.Minute)
	if u.Blocked("n1") {
		t.Fatal("the mark outlived 24 h")
	}
}

// Evidence outside the window and on another network says nothing about this one.
func TestUDPBlockWindowAndNetworks(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	u.NoteFailure("n1")
	u.NoteTCPSuccess("n1", "192.0.2.10")
	clock.Advance(UDPWindow + time.Minute)
	// A peer and a failure from before the window do not count; a fresh pair does.
	u.NoteTCPSuccess("n1", "192.0.2.10")
	for i := 0; i < UDPFailStreak-1; i++ {
		u.NoteFailure("n1")
	}
	u.NoteTCPSuccess("n1", "192.0.2.11")
	if u.Blocked("n1") {
		t.Fatal("failures older than the window counted")
	}
	u.NoteFailure("n1")
	if !u.Blocked("n1") {
		t.Fatal("a full fresh streak with two peers did not mark")
	}
	if u.Blocked("n2") {
		t.Fatal("a mark leaked to another network")
	}

	// A peer older than the window does not count either.
	u2 := NewUDPBlock(clock, nil)
	u2.NoteTCPSuccess("n2", "192.0.2.20")
	clock.Advance(UDPWindow + time.Minute)
	for i := 0; i < UDPFailStreak; i++ {
		u2.NoteFailure("n2")
	}
	u2.NoteTCPSuccess("n2", "192.0.2.21")
	if u2.Blocked("n2") {
		t.Fatal("a TCP success older than the window counted")
	}

	// The table is bounded and Forget drops a network (it was left).
	for i := 0; i < 200; i++ {
		u2.NoteFailure(string(rune('a'+i%26)) + string(rune('a'+i/26)))
	}
	u2.mu.Lock()
	kept := len(u2.nets)
	u2.mu.Unlock()
	if kept > maxUDPNets {
		t.Fatalf("%d networks kept, want at most %d", kept, maxUDPNets)
	}
	u2.Forget("n2")
	if u2.Blocked("n2") {
		t.Fatal("Forget kept the mark")
	}
}

// Dial learns from the race: a UDP carrier that fails (or is still silent when TCP wins) is a
// failure; TCP winning to two different peers with six failures in a row marks the network. A UDP
// success clears it.
func TestDialMarksTheNetworkWhereUDPDoesNotGetThrough(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	r := NewRegistry()
	r.RegisterDialer(objects.SuiteNoise3, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		return nil, errors.New("noise3: no answer")
	}))
	r.RegisterDialer(objects.SuiteReality2TCP, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		return newTestCarrier(), nil
	}))
	r.RegisterDialer(objects.SuiteReality2QUIC, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		return newTestCarrier(), nil
	}))
	cfg := DialConfig{Registry: r, Clock: clock, Jitter: func() time.Duration { return 0 },
		UDP: u, NetworkID: func() string { return "n1" }}
	ctx := context.Background()
	dial := func(host string) {
		t.Helper()
		atts := []Attempt{dialAttemptHost(objects.SuiteNoise3, host), dialAttemptHost(objects.SuiteReality2TCP, host)}
		if _, a, err := Dial(ctx, DialRequest{}, atts, cfg); err != nil || a.Suite != objects.SuiteReality2TCP {
			t.Fatalf("dial %s: %+v %v", host, a, err)
		}
	}
	for i := 0; i < UDPFailStreak; i++ {
		dial("192.0.2.10")
	}
	if u.Blocked("n1") {
		t.Fatal("one peer marked the network")
	}
	dial("192.0.2.11")
	if !u.Blocked("n1") {
		t.Fatal("six UDP failures with TCP wins to two peers did not mark the network")
	}

	// TCP still works while the mark is on: it is only the plan that stops trying UDP.
	if _, a, err := Dial(ctx, DialRequest{}, []Attempt{dialAttemptHost(objects.SuiteReality2TCP, "192.0.2.10")}, cfg); err != nil || a.Suite != objects.SuiteReality2TCP {
		t.Fatalf("TCP while marked: %+v %v", a, err)
	}
	// A UDP carrier that gets through clears the mark.
	if _, a, err := Dial(ctx, DialRequest{}, []Attempt{dialAttemptHost(objects.SuiteReality2QUIC, "192.0.2.10")}, cfg); err != nil || a.Suite != objects.SuiteReality2QUIC {
		t.Fatalf("UDP win: %+v %v", a, err)
	}
	if u.Blocked("n1") {
		t.Fatal("a UDP success did not clear the mark")
	}
}

// Fix2, finding 1: a TCP win does not end the UDP story. A UDP attempt that is still silent when
// TCP wins is left in the background, reaches its own deadline, and the network gets one failure
// for it — the evidence a fast TCP win (300–600 ms) used to hide. Dial itself does not wait.
func TestDialCountsASilentUDPAtItsDeadlineAfterTCPWins(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	started := make(chan uint32, 4)
	udpDone := make(chan struct{})
	r := NewRegistry()
	r.RegisterDialer(objects.SuiteNoise3, dialFunc(func(ctx context.Context, _ DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteNoise3
		defer close(udpDone)
		<-ctx.Done()
		return nil, ctx.Err()
	}))
	r.RegisterDialer(objects.SuiteReality2TCP, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteReality2TCP
		return newTestCarrier(), nil
	}))
	cfg := DialConfig{Registry: r, Clock: clock, Jitter: func() time.Duration { return 0 },
		UDP: u, NetworkID: func() string { return "n1" }}
	res := runDial(context.Background(), DialRequest{}, []Attempt{
		dialAttempt(objects.SuiteNoise3), dialAttempt(objects.SuiteReality2TCP)}, cfg)
	if got := waitStarted(t, started); got != objects.SuiteNoise3 {
		t.Fatalf("first started: %d", got)
	}
	clock.Advance(300 * time.Millisecond) // the TCP attempt starts while noise3 is still silent
	if got := waitStarted(t, started); got != objects.SuiteReality2TCP {
		t.Fatalf("second started: %d", got)
	}
	if got := waitDial(t, res); got.e != nil || got.a.Suite != objects.SuiteReality2TCP {
		t.Fatalf("Dial: %+v", got)
	}
	// The connection was not held back for the UDP deadline, and the UDP attempt is still running.
	select {
	case <-udpDone:
		t.Fatal("Dial closed the UDP attempt instead of leaving it to its own deadline")
	default:
	}
	if got := udpFails(u, "n1"); got != 0 {
		t.Fatalf("%d UDP failures before the deadline, want 0", got)
	}
	clock.Advance(4 * time.Second) // the UDP attempt reaches its deadline
	waitUDPFails(t, u, "n1", 1)
}

// M1: the window bounds the whole streak, not the gap between two failures. Six failures nine
// minutes apart span 45 minutes and say nothing about the network the device is on now.
func TestUDPFailuresSpreadOverTheWindowDoNotMark(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	for i := 0; i < UDPFailStreak; i++ {
		u.NoteTCPSuccess("n1", "192.0.2.10")
		u.NoteTCPSuccess("n1", "192.0.2.11")
		u.NoteFailure("n1")
		clock.Advance(9 * time.Minute)
	}
	if u.Blocked("n1") {
		t.Fatal("six failures spanning 45 minutes marked the network")
	}
}

// The same six failures inside the window still mark it: the window is a bound, not a bug.
func TestUDPFailuresInsideTheWindowMark(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	for i := 0; i < UDPFailStreak; i++ {
		u.NoteTCPSuccess("n1", "192.0.2.10")
		u.NoteTCPSuccess("n1", "192.0.2.11")
		u.NoteFailure("n1")
		clock.Advance(time.Minute)
	}
	if !u.Blocked("n1") {
		t.Fatal("six failures within the window did not mark the network")
	}
}

// Fix2, finding 1, the other side: a UDP carrier that answers after TCP won is not a failure. It
// got through, so the network does not cut UDP; the late carrier is closed by the race.
func TestDialDoesNotCountAUDPThatAnswersAfterTCPWins(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	started := make(chan uint32, 4)
	release := make(chan struct{})
	late := newTestCarrier()
	r := NewRegistry()
	r.RegisterDialer(objects.SuiteNoise3, dialFunc(func(ctx context.Context, _ DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteNoise3
		select {
		case <-release:
			return late, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	r.RegisterDialer(objects.SuiteReality2TCP, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteReality2TCP
		return newTestCarrier(), nil
	}))
	cfg := DialConfig{Registry: r, Clock: clock, Jitter: func() time.Duration { return 0 },
		UDP: u, NetworkID: func() string { return "n1" }}
	res := runDial(context.Background(), DialRequest{}, []Attempt{
		dialAttempt(objects.SuiteNoise3), dialAttempt(objects.SuiteReality2TCP)}, cfg)
	if got := waitStarted(t, started); got != objects.SuiteNoise3 {
		t.Fatalf("first started: %d", got)
	}
	clock.Advance(400 * time.Millisecond)
	if got := waitStarted(t, started); got != objects.SuiteReality2TCP {
		t.Fatalf("second started: %d", got)
	}
	if got := waitDial(t, res); got.e != nil || got.a.Suite != objects.SuiteReality2TCP {
		t.Fatalf("Dial: %+v", got)
	}
	clock.Advance(100 * time.Millisecond) // 500 ms: the UDP attempt answers after the TCP win
	close(release)
	select {
	case <-late.closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("the late UDP carrier was not closed")
	}
	if got := udpFails(u, "n1"); got != 0 {
		t.Fatalf("%d UDP failures for a carrier that got through, want 0", got)
	}
	if u.Blocked("n1") {
		t.Fatal("a slow but live UDP marked the network")
	}
}

// Fix2, finding 1: a dial the caller abandons says nothing about the network. Its leftover UDP
// attempt still ends at its deadline, but no failure is recorded: only a TCP win is evidence.
func TestDialDoesNotCountALeftoverUDPOfAnAbandonedDial(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	started := make(chan uint32, 4)
	r := NewRegistry()
	r.RegisterDialer(objects.SuiteNoise3, dialFunc(func(ctx context.Context, _ DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteNoise3
		<-ctx.Done()
		return nil, ctx.Err()
	}))
	r.RegisterDialer(objects.SuiteReality2TCP, dialFunc(func(ctx context.Context, _ DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteReality2TCP
		<-ctx.Done()
		return nil, ctx.Err()
	}))
	cfg := DialConfig{Registry: r, Clock: clock, Jitter: func() time.Duration { return 0 },
		UDP: u, NetworkID: func() string { return "n1" }}
	ctx, cancel := context.WithCancel(context.Background())
	res := runDial(ctx, DialRequest{}, []Attempt{
		dialAttempt(objects.SuiteNoise3), dialAttempt(objects.SuiteReality2TCP)}, cfg)
	if got := waitStarted(t, started); got != objects.SuiteNoise3 {
		t.Fatalf("first started: %d", got)
	}
	clock.Advance(400 * time.Millisecond)
	if got := waitStarted(t, started); got != objects.SuiteReality2TCP {
		t.Fatalf("second started: %d", got)
	}
	cancel()
	if got := waitDial(t, res); !errors.Is(got.e, context.Canceled) {
		t.Fatalf("Dial error = %v, want context.Canceled", got.e)
	}
	clock.Advance(4 * time.Second) // the leftover UDP attempt reaches its deadline
	if got := udpFails(u, "n1"); got != 0 {
		t.Fatalf("%d UDP failures for an abandoned dial, want 0", got)
	}
}

// Fix2, finding 1: the mark now accrues on an ordinary network where TCP wins in 300–600 ms. Six
// dials that leave a silent UDP to its deadline, with TCP reaching two peers, mark the network.
func TestFastTCPWinsAccumulateTheUDPBlock(t *testing.T) {
	clock := newFakeClock()
	marks := 0
	u := NewUDPBlock(clock, func(string) { marks++ })
	started := make(chan uint32, 4)
	r := NewRegistry()
	r.RegisterDialer(objects.SuiteNoise3, dialFunc(func(ctx context.Context, _ DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteNoise3
		<-ctx.Done()
		return nil, ctx.Err()
	}))
	r.RegisterDialer(objects.SuiteReality2TCP, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		started <- objects.SuiteReality2TCP
		return newTestCarrier(), nil
	}))
	cfg := DialConfig{Registry: r, Clock: clock, Jitter: func() time.Duration { return 0 },
		UDP: u, NetworkID: func() string { return "n1" }}
	dial := func(host string) {
		t.Helper()
		res := runDial(context.Background(), DialRequest{}, []Attempt{
			dialAttemptHost(objects.SuiteNoise3, host), dialAttemptHost(objects.SuiteReality2TCP, host)}, cfg)
		if got := waitStarted(t, started); got != objects.SuiteNoise3 {
			t.Fatalf("dial %s: first started: %d", host, got)
		}
		clock.Advance(300 * time.Millisecond)
		if got := waitStarted(t, started); got != objects.SuiteReality2TCP {
			t.Fatalf("dial %s: second started: %d", host, got)
		}
		if got := waitDial(t, res); got.e != nil || got.a.Suite != objects.SuiteReality2TCP {
			t.Fatalf("dial %s: %+v", host, got)
		}
		clock.Advance(4 * time.Second) // the leftover UDP attempt reaches its deadline
	}
	for i := 0; i < UDPFailStreak; i++ {
		dial("192.0.2.10")
		waitUDPFails(t, u, "n1", i+1)
	}
	if u.Blocked("n1") || marks != 0 {
		t.Fatal("one peer marked the network")
	}
	dial("192.0.2.11")
	if !u.Blocked("n1") || marks != 1 {
		t.Fatalf("six fast TCP wins with UDP silent to two peers did not mark: blocked %v, marks %d",
			u.Blocked("n1"), marks)
	}
}

// M3: "two different peers" is two devices, not two addresses. IPv4 and IPv6 (or a name and its IP)
// of one node are one peer; a second device is what completes the evidence.
func TestUDPPeersAreDifferentDevicesNotAddresses(t *testing.T) {
	clock := newFakeClock()
	u := NewUDPBlock(clock, nil)
	r := NewRegistry()
	r.RegisterDialer(objects.SuiteNoise3, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		return nil, errors.New("noise3: no answer")
	}))
	r.RegisterDialer(objects.SuiteReality2TCP, dialFunc(func(context.Context, DialRequest) (mux.Carrier, error) {
		return newTestCarrier(), nil
	}))
	cfg := DialConfig{Registry: r, Clock: clock, Jitter: func() time.Duration { return 0 },
		UDP: u, NetworkID: func() string { return "n1" }}
	dial := func(card *objects.Card, host string) {
		t.Helper()
		atts := []Attempt{dialAttemptHost(objects.SuiteNoise3, host), dialAttemptHost(objects.SuiteReality2TCP, host)}
		if _, a, err := Dial(context.Background(), DialRequest{Card: card}, atts, cfg); err != nil || a.Suite != objects.SuiteReality2TCP {
			t.Fatalf("dial %s: %+v %v", host, a, err)
		}
	}
	one := &objects.Card{DeviceID: [32]byte{1}}
	two := &objects.Card{DeviceID: [32]byte{2}}
	for i := 0; i < UDPFailStreak; i++ {
		dial(one, "192.0.2.10")
	}
	dial(one, "2001:db8::10") // the same device, another address
	if u.Blocked("n1") {
		t.Fatal("two addresses of one device counted as two peers")
	}
	dial(two, "192.0.2.12")
	if !u.Blocked("n1") {
		t.Fatal("TCP reaching a second device did not mark the network")
	}
}
