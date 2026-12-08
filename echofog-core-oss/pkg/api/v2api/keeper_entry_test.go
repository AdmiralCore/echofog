package v2api

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/stretchr/testify/require"
)

// fakeEntry is the session with the entry node, as the keeper of a phone asks for it.
type fakeEntry struct {
	mu    sync.Mutex
	named bool
	live  bool
	end   chan struct{}
}

func (f *fakeEntry) session() (<-chan struct{}, bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.end, f.live, f.named
}

// up opens a session with the entry node; the link counts it as the one session.
func (f *fakeEntry) up(link *fakeLink) {
	f.mu.Lock()
	f.named, f.live, f.end = true, true, make(chan struct{})
	f.mu.Unlock()
	link.setSessions(1)
}

// down ends it.
func (f *fakeEntry) down(link *fakeLink) {
	f.mu.Lock()
	f.live = false
	if f.end != nil {
		close(f.end)
		f.end = nil
	}
	f.mu.Unlock()
	link.setSessions(0)
}

func entryKeeper(probe NetProbe, link *fakeLink, entry *fakeEntry, now func() time.Time, cards *atomic.Int32) *Keeper {
	return NewKeeper(KeeperConfig{
		now:        now,
		probe:      probe,
		sessions:   link.count,
		background: func() v2node.Background { return v2node.BackgroundForeground },
		dialCards: func(context.Context) (int, string) {
			if cards != nil {
				cards.Add(1)
			}
			return 0, ""
		},
		dialEntries:     link.dial,
		entrySession:    entry.session,
		interval:        5 * time.Second,
		timeout:         2 * time.Second,
		offlineInterval: 30 * time.Second,
		minBackoff:      time.Second,
		maxBackoff:      60 * time.Second,
		jitter:          func(d time.Duration) time.Duration { return d },
		syncDial:        true,
	})
}

// A session with another node is no way to the entry node: the mailbox and the contacts' way in start
// at the entry node, so the keeper dials it while it has no session.
func TestTheKeeperOfAPhoneWantsASessionWithTheEntryNode(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	link.setSessions(1) // a node the DHT reached
	entry := &fakeEntry{named: true}
	var cards atomic.Int32
	k := entryKeeper(&fakeProbe{fp: "wifi", up: true}, link, entry, func() time.Time { return now }, &cards)

	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone(), "no session with the entry node: it is dialed")
	require.Equal(t, LinkConnecting, k.Status().State)
	require.Zero(t, cards.Load(), "a phone dials the entry node, not the cards it happens to know")
}

func TestTheKeeperOfAPhoneIsConnectedWhileTheEntrySessionLives(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	entry := &fakeEntry{}
	entry.up(link)
	k := entryKeeper(&fakeProbe{fp: "wifi", up: true}, link, entry, func() time.Time { return now }, nil)

	k.step(ctx, now)
	require.Equal(t, LinkConnected, k.Status().State)
	require.Zero(t, link.dialsDone())
}

// A session that ended soon after the keeper saw it did not last: the next dial waits for the pause.
func TestTheKeeperWaitsAfterASessionThatDidNotLast(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	entry := &fakeEntry{}
	entry.up(link)
	k := entryKeeper(&fakeProbe{fp: "wifi", up: true}, link, entry, func() time.Time { return now }, nil)
	k.step(ctx, now)

	now = now.Add(3 * time.Second)
	entry.down(link)
	k.step(ctx, now)
	require.Zero(t, link.dialsDone(), "the session lasted 3 s: the keeper waits")

	now = now.Add(500 * time.Millisecond)
	k.step(ctx, now)
	require.Zero(t, link.dialsDone(), "the pause is not over")

	now = now.Add(600 * time.Millisecond)
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone(), "the pause is over")
}

// A session that lasted is dialed again at once.
func TestTheKeeperDialsAtOnceAfterASessionThatLasted(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	entry := &fakeEntry{}
	entry.up(link)
	k := entryKeeper(&fakeProbe{fp: "wifi", up: true}, link, entry, func() time.Time { return now }, nil)
	k.step(ctx, now)

	now = now.Add(time.Minute)
	entry.down(link)
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone())
}

// A wake ends the pause once: what the keeper cannot see changed (an entry was added, the app came
// back to the foreground).
func TestAWakeEndsThePause(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone(), "the first dial brings nothing: the pause begins")
	k.step(ctx, now.Add(100*time.Millisecond))
	require.Equal(t, 1, link.dialsDone(), "inside the pause")

	k.Wake()
	k.step(ctx, now.Add(200*time.Millisecond))
	require.Equal(t, 2, link.dialsDone(), "a wake dials through the pause")
	k.step(ctx, now.Add(300*time.Millisecond))
	require.Equal(t, 2, link.dialsDone(), "and only once")
}

// The platform tells of a change of the network: the keeper moves the sessions and looks at once.
func TestTheNetworkChangeOfThePlatformMovesTheSessionsAndWakes(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	var moved atomic.Int32
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })
	k.cfg.networkChanged = func(context.Context) error { moved.Add(1); return nil }
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone())

	k.NetworkChanged(ctx)
	require.Equal(t, int32(1), moved.Load(), "the sessions are moved once")
	k.step(ctx, now.Add(100*time.Millisecond))
	require.Equal(t, 2, link.dialsDone(), "and the keeper dials without waiting for its pause")
}

// The end of the session with the entry node wakes a running keeper at once, and the pause after a
// session that did not last ends by itself: no tick is waited for.
func TestARunningKeeperSeesTheEndOfTheEntrySession(t *testing.T) {
	link := &fakeLink{join: true}
	entry := &fakeEntry{}
	entry.up(link)
	var watched atomic.Int32
	k := entryKeeper(&fakeProbe{fp: "wifi", up: true}, link, entry, time.Now, nil)
	k.cfg.interval = time.Hour
	k.cfg.minBackoff = 200 * time.Millisecond
	k.cfg.watching = func() { watched.Add(1) }
	k.Start(context.Background())
	defer k.Stop()

	require.Eventually(t, func() bool { return watched.Load() == 1 }, 3*time.Second, 10*time.Millisecond,
		"the keeper waits for the end of the session")
	entry.down(link)
	require.Eventually(t, func() bool { return link.dialsDone() >= 1 }, 5*time.Second, 20*time.Millisecond,
		"the keeper dialed again after the pause, with no tick to wait for")
}

// A fetch the system schedules dials the entry node and waits for it: one dial, however many ask, and
// a run that is out already is waited for, not skipped.
func TestDialAndWaitDialsOnceAndWaitsForARunInFlight(t *testing.T) {
	ctx := context.Background()
	link := &fakeLink{join: true, block: make(chan struct{}), started: make(chan struct{}, 4)}
	now := time.Unix(1_700_000_000, 0)
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })

	first, second := make(chan struct{}), make(chan struct{})
	go func() { k.DialAndWait(ctx); close(first) }()
	<-link.started
	go func() { k.DialAndWait(ctx); close(second) }()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-first:
		t.Fatal("the dial returned before it was over")
	case <-second:
		t.Fatal("the second caller did not wait for the run in flight")
	default:
	}
	close(link.block)
	for _, c := range []chan struct{}{first, second} {
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("DialAndWait did not return when the run ended")
		}
	}
	require.Equal(t, 1, link.dialsDone(), "the second caller waited for the run, it did not dial")
}

func TestDialAndWaitLeavesALivingEntrySessionAlone(t *testing.T) {
	link := &fakeLink{}
	entry := &fakeEntry{}
	entry.up(link)
	now := time.Unix(1_700_000_000, 0)
	k := entryKeeper(&fakeProbe{fp: "wifi", up: true}, link, entry, func() time.Time { return now }, nil)
	k.DialAndWait(context.Background())
	require.Zero(t, link.dialsDone())
}

// The wait ends with the context: a fetch has its time.
func TestDialAndWaitEndsWithItsContext(t *testing.T) {
	link := &fakeLink{block: make(chan struct{}), started: make(chan struct{}, 1)}
	defer close(link.block)
	now := time.Unix(1_700_000_000, 0)
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })
	go k.DialAndWait(context.Background()) // the run in flight, blocked
	<-link.started
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { k.DialAndWait(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("DialAndWait outlived its context")
	}
}

// A wake dials through the budget of the minute too: the user added an entry or the app came back,
// and the dial must not wait for the minute to pass.
func TestAWakeDialsThroughTheSpentBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })
	k.step(ctx, now) // the first dial brings nothing
	require.Equal(t, 1, link.dialsDone())

	now = now.Add(10 * time.Second) // past the pause
	k.mu.Lock()
	k.attempts = k.attempts[:0]
	for i := 0; i < v2KeeperAttemptsLimit; i++ {
		k.attempts = append(k.attempts, now)
	}
	k.mu.Unlock()
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone(), "the budget of the minute is spent: no dial")

	k.Wake()
	k.step(ctx, now)
	require.Equal(t, 2, link.dialsDone(), "a wake dials through the budget")
}

// A phone's way in is its entry list: a card the DHT happened to learn is no way in, and the
// keeper says no-entry, not connecting.
func TestAPhoneWithNoEntryIsNoEntryEvenWhenItKnowsCards(t *testing.T) {
	phone := newHost(t, nil)
	c, err := Compose(phone.cfg)
	require.NoError(t, err)
	peer := newHostWith(t, func(h *testHost) []cards.Listener {
		// the public card is published only with a camouflaged listener beside the plain one
		cover := cards.Listener{Suite: objects.SuiteReality2QUIC, Host: "203.0.113.10", Port: 443, SNI: "example.com",
			Mask: h.device.Masking().Public()}
		return []cards.Listener{aListener(t, h), cover}
	})
	pc, err := Compose(peer.cfg)
	require.NoError(t, err)
	sctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	require.NoError(t, pc.Runtime.Start(sctx)) // the public card is sealed at start
	t.Cleanup(func() { _ = pc.Runtime.Stop(context.Background()) })
	env, ok := pc.Runtime.Cards().Own(objects.ScopePublic)
	require.True(t, ok)
	card, err := objects.VerifyCard(env, time.Now())
	require.NoError(t, err)
	a := card.Addrs()[0]
	ip, err := netip.ParseAddr(a.GetHost())
	require.NoError(t, err)
	c.Runtime.Peers().NoteSession(card, netip.AddrPortFrom(ip, uint16(a.GetPort())), time.Now())

	boot := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	e := NewEntry(EntryConfig{Runtime: c.Runtime, Boot: boot, Host: &fakeEntryHost{}})
	require.NotEmpty(t, e.KnownCards(), "the fixture must know a card")
	require.True(t, e.HasRoute(), "a desktop counts a known card as a way")

	cfg := e.KeeperConfig(nil, nil, KeeperOptions{EntrySession: true})
	require.NotNil(t, cfg.hasRoute)
	require.NotNil(t, cfg.returnSpread, "a phone spreads its dials after a return")
	require.NotNil(t, cfg.returned)
	require.False(t, cfg.hasRoute(), "a phone with no entry has no way in, whatever cards it knows")
}
