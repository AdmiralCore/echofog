package node

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Calling back after a change of the network (NETWORK-RETURN-2). What somebody writes to a node
// while it is away waits at the sender, who tries again after pauses of up to a minute; nothing
// there ends them sooner than a session with this node. So the node that returns opens one to the
// contacts whose session it lost, and each of them, seeing it up, sends at once. Nothing new goes
// on the wire: it is the session the node would open to write to them itself.
const (
	// lostMax peers are remembered, for lostKeep from the moment their session was last seen.
	lostMax  = 16
	lostKeep = time.Hour
	// callBackMax of them are called after one change, the latest first.
	callBackMax     = 8
	callBackTimeout = 8 * time.Second
)

// callBackWaits are the pauses before each try of a round: the relay may take a few seconds to be
// there again, and a peer that is away itself is given up on.
var callBackWaits = []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

type lostPeers struct {
	mu      sync.Mutex
	seen    map[DeviceID]time.Time
	calling bool // a round is out
}

// rememberLost notes the peer of a session the network is taking, or may be taking, away. Only a
// contact is noted, on a session of the node's own identity: the node calls nobody back whom the
// user did not choose, and a throwaway identity stays one.
func (r *Runtime) rememberLost(est *session.Established) {
	if est == nil || est.Peer == nil || est.Session == nil || est.Local.Device == nil ||
		DeviceID(est.Local.Device.ID()) != r.identity.DeviceID || !r.contactAccepted(est.Peer.NodeID) {
		return
	}
	now := r.carrierClock.Now()
	r.lost.mu.Lock()
	defer r.lost.mu.Unlock()
	if r.lost.seen == nil {
		r.lost.seen = map[DeviceID]time.Time{}
	}
	device := DeviceID(est.Peer.DeviceID)
	if _, known := r.lost.seen[device]; !known && len(r.lost.seen) >= lostMax {
		var oldest DeviceID
		var oldestAt time.Time
		first := true
		for d, at := range r.lost.seen {
			if first || at.Before(oldestAt) {
				oldest, oldestAt, first = d, at, false
			}
		}
		delete(r.lost.seen, oldest)
	}
	r.lost.seen[device] = now
}

// rememberPathLost is rememberLost for a path that failed: after a long outage the session is gone
// by the time the platform reports the return. It runs inside the call that ends the path, so the
// application is asked about the contact on a goroutine of its own.
func (r *Runtime) rememberPathLost(f mux.PathFailure) {
	if r.table == nil {
		return
	}
	for _, est := range r.table.Sessions() {
		if est != nil && est.SID == f.SID {
			if r.track() {
				go func() {
					defer r.wg.Done()
					r.rememberLost(est)
				}()
			}
			return
		}
	}
}

// toCall are the peers a try calls, the latest first; the expired ones are forgotten.
func (r *Runtime) toCall() []DeviceID {
	now := r.carrierClock.Now()
	r.lost.mu.Lock()
	defer r.lost.mu.Unlock()
	var out []DeviceID
	for d, at := range r.lost.seen {
		if now.Sub(at) > lostKeep {
			delete(r.lost.seen, d)
			continue
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b DeviceID) int { return r.lost.seen[b].Compare(r.lost.seen[a]) })
	return out[:min(len(out), callBackMax)]
}

func (r *Runtime) forgetLost(d DeviceID) {
	r.lost.mu.Lock()
	defer r.lost.mu.Unlock()
	delete(r.lost.seen, d)
}

// callBack runs one round of calls, unless one is out already. It is started only when a change of
// the network lifted pauses, so the limits of that bound the rounds too (netreturn.go).
func (r *Runtime) callBack() {
	r.lost.mu.Lock()
	if r.lost.calling || len(r.lost.seen) == 0 {
		r.lost.mu.Unlock()
		return
	}
	r.lost.calling = true
	r.lost.mu.Unlock()
	done := func() {
		r.lost.mu.Lock()
		r.lost.calling = false
		r.lost.mu.Unlock()
	}
	if !r.track() {
		done()
		return
	}
	go func() {
		defer r.wg.Done()
		defer done()
		ctx := r.ctx
		for _, wait := range callBackWaits {
			if wait > 0 && !r.repairWait(ctx, jittered(wait)) {
				return
			}
			var wg sync.WaitGroup
			for _, d := range r.toCall() {
				wg.Add(1)
				go func() {
					defer wg.Done()
					r.callPeer(ctx, d)
				}()
			}
			wg.Wait()
		}
	}()
}

// callPeer makes sure there is a session with the peer that has a path.
func (r *Runtime) callPeer(ctx context.Context, d DeviceID) {
	if est := r.liveMainSessionExcept(d, nil); est != nil {
		if _, _, ok := est.Paths(); ok {
			r.forgetLost(d)
			return
		}
	}
	dctx, cancel := context.WithTimeout(ctx, callBackTimeout)
	defer cancel()
	if _, _, err := r.Session(dctx, d, DialOpt{}); err == nil {
		r.forgetLost(d)
	}
}
