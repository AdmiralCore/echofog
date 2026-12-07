package node_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// reachClientWith is newReachClient with a change of the runtime configuration.
func reachClientWith(t *testing.T, mutate func(*node.Config)) *reachClient {
	t.Helper()
	c := &reachClient{}
	c.testNode = newTestNodeFull(t, cards.Hidden, false, nil, nil,
		func(cc *cards.Config) { cc.Listeners = nil },
		func(cfg *node.Config) {
			m, err := access.New(access.Config{KV: cfg.Store.Store(access.Namespace), Cards: cfg.Cards, NoListener: true})
			if err != nil {
				t.Fatalf("access without a listener: %v", err)
			}
			c.mgr, cfg.Access, cfg.Chat = m, m, true
			if mutate != nil {
				mutate(cfg)
			}
		})
	t.Cleanup(c.mgr.Close)
	c.start(t)
	return c
}

// joinPair is join that also gives the carrier pair of the session with the relay, to break it.
func (c *reachClient) joinPair(t *testing.T, r *reachRelay) *memcarrier.Pair {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pair := memcarrier.NewQUIC()
	r.queue.push(pair.Server)
	if _, _, err := c.rt.Session(ctx, r.id.DeviceID, node.DialOpt{Card: r.peerCard(t), Carrier: pair.Client}); err != nil {
		t.Fatalf("join the relay: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	return pair
}

// asBuilt runs a test client with the profile the desktop build runs with.
func asBuilt(c *node.Config) { c.Profile = node.DefaultProfile(node.PlatformDesktop) }

// The client builds offer path-migration; a server node does not (CALL-RELAY-1).
func TestClientProfilesOfferPathMigration(t *testing.T) {
	t.Parallel()
	for _, p := range []node.Platform{node.PlatformDesktop, node.PlatformAndroid, node.PlatformIOS} {
		if !node.DefaultProfile(p).PathMigration {
			t.Errorf("%v does not offer path-migration", p)
		}
	}
	if node.DefaultProfile(node.PlatformServer).PathMigration {
		t.Error("a server node offers path-migration")
	}
}

// relayedCall is a caller and a callee without a listener, connected through the relay by the
// callee's link, with call media flowing from the caller.
type relayedCall struct {
	relay          *reachRelay
	caller, callee *reachClient
	calleeLine     *memcarrier.Pair
	session        *mux.Session  // the caller's session with the callee
	linkSecret     []byte        // the secret of the callee's link the call was made by
	card           *objects.Card // the card of that link

	mu      sync.Mutex
	arrived []time.Time
}

func newRelayedCall(t *testing.T, relayCfg, callerCfg, calleeCfg func(*node.Config)) *relayedCall {
	t.Helper()
	w := &relayedCall{relay: newReachRelay(t, relayCfg)}
	w.callee, w.caller = reachClientWith(t, calleeCfg), reachClientWith(t, callerCfg)
	w.calleeLine = w.callee.joinPair(t, w.relay)
	w.caller.join(t, w.relay)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	link, _, err := w.callee.rt.ReachLink(ctx)
	if err != nil {
		t.Fatalf("the callee's link: %v", err)
	}
	card, secret := openLink(t, link)
	w.card, w.linkSecret = card, secret
	_, sess, err := w.caller.rt.Session(ctx, w.callee.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true})
	if err != nil {
		t.Fatalf("dial the callee through the relay: %v", err)
	}
	w.session = sess
	if sess.PathKinds()[mux.PathRelay] != 1 {
		t.Fatalf("paths %v, want one relay path", sess.PathKinds())
	}
	from := w.caller.id.DeviceID
	w.callee.rt.SetCallAdmit(func(d [32]byte) bool { return d == [32]byte(from) })
	w.callee.rt.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func([]byte, types.PeerID) error {
		w.mu.Lock()
		w.arrived = append(w.arrived, time.Now())
		w.mu.Unlock()
		return nil
	})
	return w
}

func (w *relayedCall) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.arrived)
}

// talk sends 1000-byte media units every 10 ms until stop is closed.
func (w *relayedCall) talk(stop <-chan struct{}) {
	payload := make([]byte, 1000)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			// a send without a path is an error and the unit is lost, as in a call
			_ = w.caller.rt.CallTransport().SendUnreliableFrame(types.PeerID(w.callee.id.DeviceID), transport.MediaAudio, payload)
		}
	}
}

// The callee's line to the relay broke and came back. The circuit died with it, and nothing opened
// another one: the card of a client without a listener has no address to repair a path to, and a
// path lost outright did not even start a repair. The call stayed silent (CALL-RELAY-1, RELAY-KEEP).
// Between two client builds the same session takes the new circuit; with a side that does not offer
// path-migration (an older build) the caller makes a new session through a new circuit.
func TestRelayedCallComesBackAfterItsCircuitDies(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		caller, callee func(*node.Config)
		sameSession    bool
	}{
		{"neither side offers path-migration", nil, nil, false},
		{"only the caller offers it", asBuilt, nil, false},
		{"only the callee offers it", nil, asBuilt, false},
		{"two client builds", asBuilt, asBuilt, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRelayedCall(t, nil, tc.caller, tc.callee)
			stop := make(chan struct{})
			defer close(stop)
			go w.talk(stop)
			waitFor(t, 10*time.Second, "media through the relay", func() bool { return w.count() > 20 })

			_ = w.calleeLine.Server.Close()
			waitFor(t, 10*time.Second, "the circuit is gone", func() bool { return w.session.PathKinds()[mux.PathRelay] == 0 })
			// The callee reconnects to the relay, as its link keeper does, a few seconds later.
			time.Sleep(2500 * time.Millisecond)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if _, old, err := w.callee.rt.Session(ctx, w.relay.id.DeviceID, node.DialOpt{}); err == nil {
				_ = old.Close()
			}
			w.callee.joinPair(t, w.relay)

			before := w.count()
			waitFor(t, 20*time.Second, "media again, with nobody opening anything", func() bool { return w.count() > before+20 })
			if !tc.sameSession {
				return
			}
			select {
			case <-w.session.Done():
				t.Fatal("the session was thrown away: its keys and streams should outlive a circuit")
			default:
			}
			if w.session.PathKinds()[mux.PathRelay] < 1 {
				t.Fatalf("paths %v: media must be back on a relay path of the same session", w.session.PathKinds())
			}
		})
	}
}

// A relay ends a circuit that has carried its limit (4 GiB by default: some 48 minutes of one
// 12 Mbit/s stream). Two client builds move the session to a new circuit before that, with no gap.
func TestRelayedSessionRenewsItsCircuitBeforeTheLimit(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, smallCircuits,
		func(c *node.Config) {
			asBuilt(c)
			c.RelayRenewAt, c.RelayRenewDrain = 300<<10, 500*time.Millisecond
		}, asBuilt)
	widest := w.talkFor(t, 13*time.Second) // about 100 KB/s: more than two limits' worth

	if n := w.count(); n < 1000 {
		t.Fatalf("only %d of about 1300 media units arrived", n)
	}
	if widest > time.Second {
		t.Fatalf("a gap of %v in the media: the circuit was not replaced before its limit", widest)
	}
	select {
	case <-w.session.Done():
		t.Fatal("the session was thrown away")
	default:
	}
	if n := w.relay.rt.RelayStats().LimitKills.Load(); n != 0 {
		t.Fatalf("the relay had to end %d circuits at their limit", n)
	}
}

// With a side that does not offer path-migration the circuit cannot be replaced ahead of time: the
// relay ends it at the limit, and the caller comes back with a new session, over and over.
func TestRelayedCallWithAnOlderPeerComesBackAfterTheLimit(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, smallCircuits,
		func(c *node.Config) {
			asBuilt(c)
			c.RelayRenewAt, c.RelayRenewDrain = 300<<10, 500*time.Millisecond
		}, nil)
	widest := w.talkFor(t, 20*time.Second)

	if n := w.count(); n < 900 {
		t.Fatalf("only %d of about 2000 media units arrived: the call did not keep coming back (widest gap %v)", n, widest)
	}
	if kills := w.relay.rt.RelayStats().LimitKills.Load(); kills < 2 {
		t.Fatalf("the relay ended %d circuits: the limit was not met twice, the row proves nothing", kills)
	}
	select {
	case <-w.session.Done():
	default:
		t.Fatalf("paths %v: without path-migration the first session cannot have lived on", w.session.PathKinds())
	}
}

func smallCircuits(c *node.Config) { c.RelayServerLimits = relay.Limits{PerCircuit: 600 << 10} }

// talkFor sends media for d and returns the widest gap between two arrivals; the media must still
// be arriving at the end.
func (w *relayedCall) talkFor(t *testing.T, d time.Duration) (widest time.Duration) {
	t.Helper()
	stop := make(chan struct{})
	go w.talk(stop)
	time.Sleep(d)
	end := time.Now()
	close(stop)
	time.Sleep(500 * time.Millisecond)

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.arrived) == 0 {
		t.Fatal("no media arrived")
	}
	for i := 1; i < len(w.arrived); i++ {
		widest = max(widest, w.arrived[i].Sub(w.arrived[i-1]))
	}
	if since := end.Sub(w.arrived[len(w.arrived)-1]); since > 5*time.Second {
		t.Fatalf("the media stopped %v before the end", since)
	}
	return widest
}
