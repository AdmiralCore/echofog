package node

import (
	"cmp"
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Why a relayed session tries no direct path: one line of the journal a minute for each peer, and
// counts by reason in the status. Neither carries an address.

const (
	noDirectEvery = time.Minute
	noDirectKept  = 10 * time.Minute // how long a reason stays in the status
	maxNoDirect   = 256

	noPathMigration = "peer has no path migration"
	peerNotAllowed  = "peer may not learn our address"
)

// DirectSkip is a reason no direct path is tried, and for how many peers: no address and no ID.
type DirectSkip struct {
	Reason string
	Peers  int
}

type noDirectPeer struct {
	reason     string
	at, logged time.Time
}

type noDirectLog struct {
	mu    sync.Mutex
	peers map[[32]byte]noDirectPeer
}

// notAsked says why a dial through a relay asked for no address, when the dial itself is the reason.
func notAsked(opt DialOpt, card *objects.Card, secret []byte, shared bool) string {
	switch {
	case len(opt.MeetSecret) > 0:
		return "dialed by the meeting secret, which asks for no addresses"
	case opt.space || opt.sharedSecret:
		return "dialed by a secret others hold too, which asks for no addresses"
	case shared && len(secret) > 0 && card.Scope == objects.ScopeInvite:
		return "dialed by an invitation, which asks for no addresses"
	}
	return ""
}

func (r *Runtime) noteNoDirect(peer [32]byte, reason string) {
	if reason == "" {
		return
	}
	l := &r.noDirect
	now := r.clock.Now()
	l.mu.Lock()
	if l.peers == nil {
		l.peers = map[[32]byte]noDirectPeer{}
	}
	p, known := l.peers[peer]
	if !known && len(l.peers) >= maxNoDirect {
		var oldest [32]byte
		var at time.Time
		for k, v := range l.peers {
			if at.IsZero() || v.at.Before(at) {
				oldest, at = k, v.at
			}
		}
		delete(l.peers, oldest)
	}
	say := !known || now.Sub(p.logged) >= noDirectEvery
	p.reason, p.at = reason, now
	if say {
		p.logged = now
	}
	l.peers[peer] = p
	l.mu.Unlock()
	if say {
		r.log.Info("node: direct path not tried", "peer", chat.ShortID(peer[:]), "reason", reason)
	}
}

// forgetNoDirect takes a peer out of the status: a direct path is tried with it now. The time of its
// last line stays.
func (r *Runtime) forgetNoDirect(peer [32]byte) {
	l := &r.noDirect
	l.mu.Lock()
	defer l.mu.Unlock()
	if p, ok := l.peers[peer]; ok {
		p.reason = ""
		l.peers[peer] = p
	}
}

func (r *Runtime) directSkipped() []DirectSkip {
	l := &r.noDirect
	now := r.clock.Now()
	count := map[string]int{}
	l.mu.Lock()
	for _, p := range l.peers {
		if p.reason != "" && now.Sub(p.at) < noDirectKept {
			count[p.reason]++
		}
	}
	l.mu.Unlock()
	var out []DirectSkip
	for reason, n := range count {
		out = append(out, DirectSkip{Reason: reason, Peers: n})
	}
	slices.SortFunc(out, func(a, b DirectSkip) int { return cmp.Compare(a.Reason, b.Reason) })
	return out
}
