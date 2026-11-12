package node

import (
	"context"
	"sync"
	"testing"
	"time"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/stretchr/testify/require"
)

// fakeProbe answers with a snapshot a test writes; no operating-system interfaces are read.
type fakeProbe struct {
	mu sync.Mutex
	fp string
	up bool
}

func (p *fakeProbe) Snapshot() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.fp, p.up
}

func (p *fakeProbe) set(fp string, up bool) {
	p.mu.Lock()
	p.fp, p.up = fp, up
	p.mu.Unlock()
}

// fakeLink is the shared state of one keeper test: live sessions and the number of dial runs.
type fakeLink struct {
	mu       sync.Mutex
	sessions int
	dials    int
	join     bool
	block    chan struct{}
	started  chan struct{}
}

func (f *fakeLink) setSessions(n int) {
	f.mu.Lock()
	f.sessions = n
	f.mu.Unlock()
}

func (f *fakeLink) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions
}

func (f *fakeLink) dialsDone() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials
}

func (f *fakeLink) dial(_ context.Context) (int, string) {
	f.mu.Lock()
	f.dials++
	join := f.join
	f.mu.Unlock()
	if f.started != nil {
		select {
		case f.started <- struct{}{}:
		default:
		}
	}
	if f.block != nil {
		<-f.block
	}
	if join {
		f.setSessions(1)
		return 1, ""
	}
	return 0, v2node.FailNoAnswer
}

func newKeeperForTest(probe v2NetProbe, link *fakeLink, now func() time.Time) *v2Keeper {
	return newV2Keeper(v2KeeperConfig{
		now:             now,
		probe:           probe,
		sessions:        link.count,
		background:      func() v2node.Background { return v2node.BackgroundForeground },
		dialCards:       func(context.Context) (int, string) { return 0, "" },
		dialEntries:     link.dial,
		interval:        5 * time.Second,
		timeout:         2 * time.Second,
		offlineInterval: 30 * time.Second,
		minBackoff:      time.Second,
		maxBackoff:      60 * time.Second,
		jitter:          func(d time.Duration) time.Duration { return d },
		syncDial:        true,
	})
}

// TestKeeperWaitsForNetworkThenConnects: without a single uplink the keeper dials nothing; when an
// uplink appears it establishes a session on the next 5 s tick, well inside the 10 s limit.
func TestKeeperWaitsForNetworkThenConnects(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "wifi-a", up: false}
	link := &fakeLink{join: true}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	k.step(ctx, now)
	require.Equal(t, v2LinkOffline, k.status().State)
	for i := 0; i < 4; i++ {
		now = now.Add(5 * time.Second)
		k.step(ctx, now)
	}
	require.Zero(t, link.dialsDone(), "no uplink: a dial only spends traffic")

	appeared := now.Add(5 * time.Second)
	now = appeared
	probe.set("wifi-b", true)
	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone())
	st := k.status()
	require.Equal(t, v2LinkConnected, st.State)
	require.Equal(t, 1, st.Sessions)
	require.LessOrEqual(t, now.Sub(appeared), 10*time.Second)
}

// TestKeeperRestoresDroppedSessions: the last session dies while the network is fine; the keeper
// brings one back within 15 s and resets its backoff.
func TestKeeperRestoresDroppedSessions(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{sessions: 1, join: true}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	k.step(ctx, now)
	require.Equal(t, v2LinkConnected, k.status().State)

	link.setSessions(0)
	dropped := now
	for i := 0; i < 3 && link.dialsDone() == 0; i++ {
		now = now.Add(5 * time.Second)
		k.step(ctx, now)
	}
	require.Equal(t, 1, link.dialsDone())
	require.Equal(t, v2LinkConnected, k.status().State)
	require.LessOrEqual(t, now.Sub(dropped), 15*time.Second)
	require.Zero(t, k.backoff, "a successful dial resets the backoff")
}

// TestKeeperBackoffGrowsAndResets: 1→2→4→…→60 s, never past the cap, and a success starts over.
func TestKeeperBackoffGrowsAndResets(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	var seen []time.Duration
	for i := 0; i < 120; i++ {
		k.step(ctx, now)
		if len(seen) == 0 || seen[len(seen)-1] != k.backoff {
			seen = append(seen, k.backoff)
		}
		now = now.Add(time.Second)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		16 * time.Second, 32 * time.Second, 60 * time.Second}
	require.Equal(t, want, seen)

	link.mu.Lock()
	link.join = true
	link.mu.Unlock()
	now = now.Add(3 * time.Second) // the next attempt is due at t+123 s
	k.step(ctx, now)
	require.Zero(t, k.backoff)
	require.Equal(t, v2LinkConnected, k.status().State)
}

// TestKeeperNetworkChangeMigratesAndRetries: a changed interface snapshot calls NetworkChanged and
// starts the keeper at once, without waiting out the backoff.
func TestKeeperNetworkChangeMigratesAndRetries(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "wifi-a", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	migrated := 0
	k.cfg.networkChanged = func(context.Context) error { migrated++; return nil }

	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone())
	require.Positive(t, k.backoff)

	probe.set("wifi-b", true)
	k.step(ctx, now)
	require.Equal(t, 1, migrated, "a network change must reach Runtime.NetworkChanged")
	require.Equal(t, 2, link.dialsDone(), "and the keeper must retry immediately")
}

// TestKeeperRespectsSuspendedBackground: a suspended app dials nothing, however good the network is.
func TestKeeperRespectsSuspendedBackground(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	k.cfg.background = func() v2node.Background { return v2node.BackgroundSuspended }

	for i := 0; i < 13; i++ {
		k.step(ctx, now)
		now = now.Add(5 * time.Second)
	}
	require.Zero(t, link.dialsDone())
	st := k.status()
	require.Equal(t, v2LinkOffline, st.State)
	require.Equal(t, v2ReasonBackground, st.Reason)
}

// TestKeeperSingleFlight: a slow dial holds the only slot; further steps do not start another run.
func TestKeeperSingleFlight(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{block: make(chan struct{}), started: make(chan struct{}, 2)}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	k.cfg.syncDial = false
	k.cfg.dialCards = link.dial
	k.cfg.dialEntries = nil

	k.step(ctx, now)
	select {
	case <-link.started:
	case <-time.After(2 * time.Second):
		t.Fatal("the keeper did not start a dial")
	}
	k.step(ctx, now)
	select {
	case <-link.started:
		t.Fatal("a second dial ran while the first was in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(link.block)
	require.Eventually(t, func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return !k.running
	}, 2*time.Second, 10*time.Millisecond)
	require.Equal(t, 1, link.dialsDone())
}

// TestNetworkStatsReportsThreeLinkStates: the facade tells the UI offline, connecting and
// connected (N), with a class and without an address.
func TestNetworkStatsReportsThreeLinkStates(t *testing.T) {
	cases := []struct {
		name string
		link v2LinkStatus
		want v2LinkStatus
	}{
		{"offline", v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork}, v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork}},
		{"connecting", v2LinkStatus{State: v2LinkConnecting, Reason: v2node.FailTimeout}, v2LinkStatus{State: v2LinkConnecting, Reason: "timeout"}},
		{"connected", v2LinkStatus{State: v2LinkConnected, Sessions: 2}, v2LinkStatus{State: v2LinkConnected, Sessions: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := &v2NetBackend{app: &stubV2App{}}
			ls := tc.link
			b.link = func() v2LinkStatus { return ls }
			got := b.GetNetworkStats()
			require.Equal(t, string(tc.want.State), got.State)
			require.Equal(t, tc.want.Reason, got.Reason)
			require.Equal(t, tc.want.Sessions, got.Sessions)
		})
	}
}
