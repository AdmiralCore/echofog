package node

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/mux"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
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
// The minute budget spreads the runs, so the clock runs for a few minutes, not for two.
func TestKeeperBackoffGrowsAndResets(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	var seen []time.Duration
	for i := 0; i < 400; i++ {
		k.step(ctx, now)
		if len(seen) == 0 || seen[len(seen)-1] != k.backoff {
			seen = append(seen, k.backoff)
		}
		now = now.Add(time.Second)
	}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		16 * time.Second, 32 * time.Second, 60 * time.Second}
	require.Equal(t, want, seen)

	k.mu.Lock()
	due := k.next
	k.mu.Unlock()
	link.mu.Lock()
	link.join = true
	link.mu.Unlock()
	now = due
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

// TestKeeperRecordsAttempts: every dial run is counted, so the offline budget can be checked and
// the counter is not a decorative field.
func TestKeeperRecordsAttempts(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	k.step(ctx, now)
	require.Equal(t, 1, link.dialsDone())
	k.mu.Lock()
	n := len(k.attempts)
	k.mu.Unlock()
	require.Equal(t, 1, n, "a dial run must be counted")
}

// TestKeeperOfflineAttemptBudget: with no route a minute passes without more than two attempts and
// without a single dial: an outage must not spend traffic.
func TestKeeperOfflineAttemptBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "wifi-a", up: false}
	link := &fakeLink{join: true}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	start := now
	for now.Sub(start) <= time.Minute {
		k.step(ctx, now)
		now = now.Add(5 * time.Second)
	}
	require.Zero(t, link.dialsDone())
	k.mu.Lock()
	attempts := len(k.attempts)
	k.mu.Unlock()
	require.LessOrEqual(t, attempts, v2KeeperAttemptsLimit, "offline must not try more than twice a minute")
}

// TestKeeperConnectingAttemptBudget: with a route but no answer, the budget of two dial runs a
// minute is enforced by the counter, not only recorded: the backoff alone would dial about six.
func TestKeeperConnectingAttemptBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	start := now
	for now.Sub(start) <= time.Minute {
		k.step(ctx, now)
		now = now.Add(5 * time.Second)
	}
	require.Equal(t, v2LinkConnecting, k.status().State)
	require.LessOrEqual(t, link.dialsDone(), v2KeeperAttemptsLimit,
		"the minute budget must limit the dial runs, not just count them")
	k.mu.Lock()
	attempts := len(k.attempts)
	k.mu.Unlock()
	require.LessOrEqual(t, attempts, v2KeeperAttemptsLimit)
}

// TestKeeperNetworkReturnIgnoresSpentBudget: when the uplink comes back the keeper dials at once,
// even if the attempts of the last minute are spent.
func TestKeeperNetworkReturnIgnoresSpentBudget(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })

	for i := 0; i <= 12; i++ {
		k.step(ctx, now)
		now = now.Add(5 * time.Second)
	}
	spent := link.dialsDone()
	require.LessOrEqual(t, spent, v2KeeperAttemptsLimit)

	probe.set("eth", false)
	k.step(ctx, now)
	now = now.Add(5 * time.Second)
	probe.set("eth", true)
	k.step(ctx, now)
	require.Equal(t, spent+1, link.dialsDone(), "a returned uplink dials at once")
}

// TestKeeperStopDoesNotWaitForSlowNetworkChange: a NetworkChanged that hangs must be bounded by the
// migrate timeout, so Stop is not delayed by a carrier dial of the migration.
func TestKeeperStopDoesNotWaitForSlowNetworkChange(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	k.cfg.interval = 10 * time.Millisecond
	k.cfg.migrate = 40 * time.Millisecond
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	k.cfg.networkChanged = func(context.Context) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		time.Sleep(300 * time.Millisecond)
		close(release)
		return nil
	}
	t.Cleanup(func() {
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
	})

	k.start(ctx)
	require.Eventually(t, func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.seen
	}, time.Second, 5*time.Millisecond, "the keeper did not take its first snapshot")
	probe.set("wifi-b", true)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the keeper did not call NetworkChanged")
	}
	began := time.Now()
	k.stop()
	require.Less(t, time.Since(began), 150*time.Millisecond,
		"Stop waited for a hanging NetworkChanged instead of its own timeout")
}

// TestKeeperStartStopNoLeak: start and stop are idempotent and leave no watcher goroutine behind.
func TestKeeperStartStopNoLeak(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	before := keeperGoroutines()
	for i := 0; i < 3; i++ {
		k := newKeeperForTest(probe, &fakeLink{}, func() time.Time { return now })
		k.start(ctx)
		k.start(ctx) // a second start during a run does nothing
		k.stop()
		k.stop() // a second stop is harmless
	}
	require.Eventually(t, func() bool { return keeperGoroutines() <= before }, 2*time.Second, 20*time.Millisecond,
		"a keeper goroutine survived Stop")
}

// TestKeeperStopWaitsForTheMigrationGoroutine: a migration is part of the keeper's work. When it
// outlives the watcher, Stop still waits for it (bounded by the migrate timeout), so a change of
// the network does not leave a goroutine behind.
func TestKeeperStopWaitsForTheMigrationGoroutine(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	k.cfg.interval = 5 * time.Millisecond
	k.cfg.migrate = 250 * time.Millisecond
	entered := make(chan struct{}, 1)
	k.cfg.networkChanged = func(context.Context) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		// Ignores the context: this is the slow carrier dial the migration timeout bounds.
		time.Sleep(500 * time.Millisecond)
		return nil
	}
	before := keeperGoroutines()
	k.start(ctx)
	require.Eventually(t, func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.seen
	}, time.Second, 5*time.Millisecond, "the keeper did not take its first snapshot")
	probe.set("wifi-b", true)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("the keeper did not call NetworkChanged")
	}
	// Let the migrate timeout pass: the watcher is free, the migration still runs.
	time.Sleep(300 * time.Millisecond)
	began := time.Now()
	k.stop()
	require.Less(t, time.Since(began), 250*time.Millisecond,
		"Stop waited past the migrate timeout")
	time.Sleep(5 * time.Millisecond)
	require.LessOrEqual(t, keeperGoroutines(), before, "a migration goroutine survived Stop")
}

// keeperGoroutines counts every goroutine the keeper starts: the watcher, the dial runs and the
// migrations. A leak of one of them is not hidden behind the others.
func keeperGoroutines() int {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "pkg/api/node.(*v2Keeper).start") ||
			strings.Contains(g, "pkg/api/node.(*v2Keeper).beginDial") ||
			strings.Contains(g, "pkg/api/node.(*v2Keeper).migrate") {
			n++
		}
	}
	return n
}

// TestKeeperDialNowIsSingleFlight: an entry added by the user goes through the keeper's one run at
// a time, not a second bootstrap run beside it.
func TestKeeperDialNowIsSingleFlight(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	probe := &fakeProbe{fp: "eth", up: true}
	link := &fakeLink{block: make(chan struct{}), started: make(chan struct{}, 2)}
	k := newKeeperForTest(probe, link, func() time.Time { return now })
	k.cfg.syncDial = false
	k.cfg.dialCards = link.dial
	k.cfg.dialEntries = nil

	k.dialNow(ctx)
	select {
	case <-link.started:
	case <-time.After(2 * time.Second):
		t.Fatal("dialNow did not start a dial")
	}
	k.dialNow(ctx)
	select {
	case <-link.started:
		t.Fatal("a second dial ran while the first was in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(link.block)
	k.stop()
	require.Equal(t, 1, link.dialsDone())
}

// routeConn is the connected UDP socket of the route probe: LocalAddr is the provider address and
// no packet is ever sent.
type routeConn struct{ local net.Addr }

func (c routeConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (c routeConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c routeConn) Close() error                     { return nil }
func (c routeConn) LocalAddr() net.Addr              { return c.local }
func (c routeConn) RemoteAddr() net.Addr             { return c.local }
func (c routeConn) SetDeadline(time.Time) error      { return nil }
func (c routeConn) SetReadDeadline(time.Time) error  { return nil }
func (c routeConn) SetWriteDeadline(time.Time) error { return nil }

func ip(s string) net.IP { return net.ParseIP(s) }

// TestInterfacesSnapshotUsesProviderRoute: up means there is a route, and the snapshot is the one
// interface that provides it — a virtual adapter with an address of its own is not an uplink.
func TestInterfacesSnapshotUsesProviderRoute(t *testing.T) {
	p := v2Interfaces{
		dial: func(network, address string) (net.Conn, error) {
			require.Equal(t, "udp", network)
			return routeConn{local: &net.UDPAddr{IP: ip("192.168.1.20")}}, nil
		},
		list: func() ([]v2Iface, error) {
			return []v2Iface{
				{Index: 1, Name: "Ethernet", MTU: 1500, Flags: net.FlagUp, Addrs: []net.IP{ip("192.168.1.20")}},
				{Index: 9, Name: "Radmin VPN", MTU: 1500, Flags: net.FlagUp, Addrs: []net.IP{ip("198.51.100.9")}},
				{Index: 12, Name: "vEthernet (WSL)", MTU: 1500, Flags: net.FlagUp, Addrs: []net.IP{ip("172.19.192.1")}},
			}, nil
		},
	}
	fp, up := p.Snapshot()
	require.True(t, up, "a provider route is an uplink")
	require.Contains(t, fp, "Ethernet")
	require.Contains(t, fp, "192.168.1.20")
	require.NotContains(t, fp, "Radmin")
	require.NotContains(t, fp, "vEthernet")
}

// TestInterfacesSnapshotWithoutRouteIsOffline: no route at all means no uplink, whatever addresses
// the virtual adapters carry.
func TestInterfacesSnapshotWithoutRouteIsOffline(t *testing.T) {
	p := v2Interfaces{
		dial: func(string, string) (net.Conn, error) { return nil, errors.New("network is unreachable") },
		list: func() ([]v2Iface, error) {
			return []v2Iface{
				{Index: 9, Name: "Radmin VPN", Flags: net.FlagUp, Addrs: []net.IP{ip("198.51.100.9")}},
				{Index: 12, Name: "vEthernet (WSL)", Flags: net.FlagUp, Addrs: []net.IP{ip("172.19.192.1")}},
			}, nil
		},
	}
	fp, up := p.Snapshot()
	require.False(t, up)
	require.NotEmpty(t, fp)
}

// TestInterfacesSnapshotIgnoresVirtualAdapterFlaps: a change of a virtual adapter that is not the
// provider does not look like a network change.
func TestInterfacesSnapshotIgnoresVirtualAdapterFlaps(t *testing.T) {
	provider := ip("192.168.1.20")
	radmin := ip("198.51.100.9")
	list := func() ([]v2Iface, error) {
		return []v2Iface{
			{Index: 1, Name: "Ethernet", Flags: net.FlagUp, Addrs: []net.IP{provider}},
			{Index: 9, Name: "Radmin VPN", Flags: net.FlagUp, Addrs: []net.IP{radmin}},
		}, nil
	}
	p := v2Interfaces{
		dial: func(string, string) (net.Conn, error) {
			return routeConn{local: &net.UDPAddr{IP: provider}}, nil
		},
		list: list,
	}
	first, up := p.Snapshot()
	require.True(t, up)
	radmin = ip("198.51.100.10")
	second, up := p.Snapshot()
	require.True(t, up)
	require.Equal(t, first, second, "a virtual adapter must not fake a NetworkChanged")
}

// TestInterfacesSnapshotVirtualDefaultRouteIsOffline: when the only default route belongs to a
// virtual adapter (Radmin, TAP, WSL vEthernet, Teredo, Hyper-V), there is no way out and the
// keeper must see offline instead of a false uplink.
func TestInterfacesSnapshotVirtualDefaultRouteIsOffline(t *testing.T) {
	for _, name := range []string{
		"Radmin VPN",
		"TAP-Windows Adapter V9",
		"vEthernet (WSL)",
		"Teredo Tunneling Pseudo-Interface",
		"vEthernet (Default Switch)",
	} {
		t.Run(name, func(t *testing.T) {
			p := v2Interfaces{
				dial: func(string, string) (net.Conn, error) {
					return routeConn{local: &net.UDPAddr{IP: ip("198.51.100.9")}}, nil
				},
				list: func() ([]v2Iface, error) {
					return []v2Iface{
						{Index: 9, Name: name, MTU: 1500, Flags: net.FlagUp, Addrs: []net.IP{ip("198.51.100.9")}},
					}, nil
				},
			}
			fp, up := p.Snapshot()
			require.False(t, up, "a virtual adapter with the only default route has no way out")
			require.NotEmpty(t, fp)
		})
	}
}

// candidateHost records the cards the candidate path dials.
type candidateHost struct {
	mu   sync.Mutex
	devs [][32]byte
}

func (h *candidateHost) Session(_ context.Context, peer v2node.DeviceID, opt v2node.DialOpt) (v2node.Peer, *mux.Session, error) {
	h.mu.Lock()
	h.devs = append(h.devs, opt.Card.DeviceID)
	h.mu.Unlock()
	return v2node.Peer{}, nil, nil
}

func (h *candidateHost) DialBootstrap(context.Context, v2node.BootstrapTarget, v2node.DialOpt) (*v2node.BootstrapResult, error) {
	return nil, nil
}

// TestDialCandidateCards: a bare bootstrap address gives a card, and the keeper must dial that card
// instead of repeating the address forever.
func TestDialCandidateCards(t *testing.T) {
	host := &candidateHost{}
	card := &objects.Card{DeviceID: [32]byte{7}}
	joined, _ := dialCandidateCards(context.Background(), host, []bootstrap.Candidate{{Card: card}})
	require.Equal(t, 1, joined)
	host.mu.Lock()
	defer host.mu.Unlock()
	require.Equal(t, [][32]byte{{7}}, host.devs)
}

// answeringHost is a bare address that answers with a card; it never gives a session directly.
type answeringHost struct {
	*candidateHost
	card *objects.Card
}

func (h *answeringHost) DialBootstrap(context.Context, v2node.BootstrapTarget, v2node.DialOpt) (*v2node.BootstrapResult, error) {
	return &v2node.BootstrapResult{Card: h.card}, nil
}

// TestDialBootstrapEntriesFollowsTheBareAddressCard: the real bootstrap run, not only the helper,
// must turn the card of a bare address into a dialed session.
func TestDialBootstrapEntriesFollowsTheBareAddressCard(t *testing.T) {
	card := &objects.Card{DeviceID: [32]byte{9}}
	host := &answeringHost{candidateHost: &candidateHost{}, card: card}
	entries := []bootstrap.Entry{{
		Kind: bootstrap.KindAddr,
		Addr: &pb.Addr{Suite: objects.SuiteNoise3, Host: "203.0.113.9", Port: 4430},
	}}
	joined, _ := dialBootstrapEntries(context.Background(), host, entries, nil)
	require.Equal(t, 1, joined)
	host.mu.Lock()
	defer host.mu.Unlock()
	require.Equal(t, [][32]byte{{9}}, host.devs)
}

// TestKeepaliveFixturesUseDocumentationAddresses guards the fixtures of this file: no address
// outside the documentation, private, loopback and link-local ranges may be committed (§3 README).
func TestKeepaliveFixturesUseDocumentationAddresses(t *testing.T) {
	src, err := os.ReadFile("v2_keepalive_test.go")
	require.NoError(t, err)
	literal := regexp.MustCompile(`\b[0-9]{1,3}(?:\.[0-9]{1,3}){3}\b`)
	doc := func(network string) net.IPMask {
		return net.IP(net.ParseIP(network)).DefaultMask()
	}
	for _, s := range literal.FindAllString(string(src), -1) {
		addr := net.ParseIP(s)
		require.NotNil(t, addr, s)
		if addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() ||
			addr.Mask(doc("192.0.2.0")).Equal(net.ParseIP("192.0.2.0")) ||
			addr.Mask(doc("198.51.100.0")).Equal(net.ParseIP("198.51.100.0")) ||
			addr.Mask(doc("203.0.113.0")).Equal(net.ParseIP("203.0.113.0")) {
			continue
		}
		t.Errorf("fixture address %s is neither a documentation nor a private address", s)
	}
}

// TestNetworkStatsUsesLiveSessions: the legacy NetworkStats of the facade counts the live sessions
// of the keeper, not the raw table that keeps a closed session until the sweep.
func TestNetworkStatsUsesLiveSessions(t *testing.T) {
	b := &v2NetBackend{app: &stubV2App{}, link: func() v2LinkStatus {
		return v2LinkStatus{State: v2LinkConnected, Sessions: 1}
	}}
	got := b.GetNetworkStats()
	require.True(t, got.Online)
	require.Equal(t, 1, got.ConnectedPeers)
	require.Equal(t, 1, got.Sessions)

	b.link = func() v2LinkStatus { return v2LinkStatus{State: v2LinkOffline, Reason: v2ReasonNetwork} }
	got = b.GetNetworkStats()
	require.False(t, got.Online, "a dead session in the table is not a connection")
	require.Zero(t, got.ConnectedPeers)
	require.Zero(t, got.Sessions)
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
