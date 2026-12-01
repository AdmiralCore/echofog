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

// relayedCall is a caller and a callee without a listener, connected through the relay by the
// callee's link, with call media flowing from the caller.
type relayedCall struct {
	relay          *reachRelay
	caller, callee *reachClient
	calleeLine     *memcarrier.Pair
	session        *mux.Session // the caller's session with the callee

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
// As the builds are (no path-migration) the caller makes a new session through a new circuit; with
// path-migration the same session takes the new circuit.
func TestRelayedCallComesBackAfterItsCircuitDies(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cfg         func(*node.Config)
		sameSession bool
	}{
		{"as the builds are", nil, false},
		{"with path-migration", pathFeatures, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newRelayedCall(t, nil, tc.cfg, tc.cfg)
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
// 12 Mbit/s stream). With path-migration the caller moves the session to a new circuit before that,
// with no gap. (The builds do not offer path-migration yet: there the circuit is replaced only after
// the relay ends it, with a new session.)
func TestRelayedSessionRenewsItsCircuitBeforeTheLimit(t *testing.T) {
	w := newRelayedCall(t,
		func(c *node.Config) { c.RelayServerLimits = relay.Limits{PerCircuit: 600 << 10} },
		func(c *node.Config) {
			pathFeatures(c)
			c.RelayRenewAt, c.RelayRenewDrain = 300<<10, 500*time.Millisecond
		}, pathFeatures)
	stop := make(chan struct{})
	go w.talk(stop)
	// about 100 KB/s: more than two limits' worth
	time.Sleep(13 * time.Second)
	close(stop)
	time.Sleep(500 * time.Millisecond)

	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.arrived) < 1000 {
		t.Fatalf("only %d of about 1300 media units arrived", len(w.arrived))
	}
	var widest time.Duration
	for i := 1; i < len(w.arrived); i++ {
		widest = max(widest, w.arrived[i].Sub(w.arrived[i-1]))
	}
	if widest > 700*time.Millisecond {
		t.Fatalf("a gap of %v in the media: the circuit was not replaced before its limit", widest)
	}
	if end := time.Since(w.arrived[len(w.arrived)-1]); end > 2*time.Second {
		t.Fatalf("the media stopped %v ago", end)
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
