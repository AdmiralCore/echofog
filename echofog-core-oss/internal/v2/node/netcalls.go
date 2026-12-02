package node

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Calling back after a change of the network (NETWORK-RETURN-2). What somebody writes to a node
// while it is away waits at the sender, who tries again after pauses of up to a minute; nothing
// there ends them sooner than a session with this node. So the node that returns opens one to the
// contacts whose session it lost, and each of them, seeing it up, sends at once. Nothing new goes
// on the wire: it is the session the node would open to write to them itself. Which of them, and
// how often, netcalls_round.go says.
const (
	// lostMax peers are remembered, for lostKeep from the moment their session was last seen.
	lostMax         = 16
	lostKeep        = time.Hour
	callBackTimeout = 8 * time.Second
)

// callBackWaits are the pauses before each try of a round: the relay may take a few seconds to be
// there again.
var callBackWaits = []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}

type lostPeers struct {
	mu      sync.Mutex
	seen    map[DeviceID]lostPeer
	calls   map[DeviceID]*callState // the pauses of those called (netcalls_round.go)
	calling bool                    // a round is out
}

type lostPeer struct {
	at      time.Time
	account [32]byte
}

// rememberLost notes the peer of a session the network is taking, or may be taking, away. Only a
// contact is noted, on a session of the node's own identity: the node calls nobody back whom the
// user did not choose, and a throwaway identity stays one.
func (r *Runtime) rememberLost(est *session.Established) {
	if est == nil || est.Peer == nil || est.Session == nil || est.Local.Device == nil ||
		DeviceID(est.Local.Device.ID()) != r.identity.DeviceID || !r.contactAccepted(est.Peer.NodeID) {
		return
	}
	r.noteLost(DeviceID(est.Peer.DeviceID), est.Peer.NodeID)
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
		r.callRound(
			func(d time.Duration) bool { return r.repairWait(ctx, jittered(d)) },
			r.relayThere,
			r.letters,
			func(d DeviceID) callOutcome { return r.callPeer(ctx, d) })
	}()
}

// relayThere says whether the node holds a session it opened to a relay.
func (r *Runtime) relayThere() bool {
	if r.table == nil {
		return false
	}
	for _, est := range r.table.Sessions() {
		if liveSession(est) && est.Role == session.RoleInitiator && est.Peer != nil && est.Peer.Flags&objects.FlagRelay != 0 {
			return true
		}
	}
	return false
}

// letters is what chat/2 knows of the letters: for whom they wait and with whom there were some.
func (r *Runtime) letters() (map[[32]byte]bool, map[[32]byte]time.Time) {
	svc := r.Chat()
	if svc == nil {
		return nil, nil
	}
	return svc.Waiting(), svc.Talked()
}

// callPeer makes sure there is a session with the peer that has a path. The dial goes through one
// relay only, so that a call is one CONNECT.
func (r *Runtime) callPeer(ctx context.Context, d DeviceID) callOutcome {
	if est := r.liveMainSessionExcept(d, nil); est != nil {
		if _, _, ok := est.Paths(); ok {
			return callThere
		}
	}
	dctx, cancel := context.WithTimeout(ctx, callBackTimeout)
	defer cancel()
	_, _, err := r.Session(dctx, d, DialOpt{oneRelay: true})
	switch {
	case err == nil:
		return callAnswered
	case errors.Is(err, relay.ErrNoRelay):
		return callNotSent
	}
	return callSilent
}
