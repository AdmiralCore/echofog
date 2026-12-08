package mux

// Paths of the local network (wire.md §8.6): bound unproven, proven by PONGs of their own, and
// what datagrams may go on.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// provePongs is how many PONGs in a row, spread over Timers.ProveSpan, prove a path.
const provePongs = 3

// BindOptions says how AcceptPath takes a PATH_BIND.
type BindOptions struct {
	// Unproven: the path carries PING and PONG only until enough PONGs came back on it (wire.md §8.6).
	Unproven bool
	// Allow says whether the session may take a path on this carrier. Nil allows none.
	Allow func(sid [16]byte) bool
	// Bound, when set, is told the ID of the path that was bound.
	Bound func(id uint64)
}

// AcceptPath binds a carrier the peer opened that may do nothing but add a path: its stream 0 MUST
// start with a PATH_BIND of a session Allow accepts. Anything else closes it without a word.
func (b *Binder) AcceptPath(ctx context.Context, g *Guard, kind PathKind, opt BindOptions) (*Session, error) {
	s, _, err := b.accept(ctx, g, kind, &opt)
	return s, err
}

// BindPathUnproven is BindPath for a path that has to be proven before it is used (wire.md §8.6).
func (s *Session) BindPathUnproven(ctx context.Context, g *Guard, kind PathKind) (uint64, error) {
	return s.bindPath(ctx, g, kind, false, true)
}

// MediaKinds counts, per kind, the paths datagrams may go on: the proven ones, and of those only
// the healthy ones while there is a healthy one of a kind the caller may use. only names those
// kinds; none means every kind. A healthy path of a kind the caller may not use says nothing about
// the ones it may: the late one of those is still all there is (wire.md §8.6).
func (s *Session) MediaKinds(only ...PathKind) map[PathKind]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	healthy := false
	for _, p := range s.paths {
		healthy = healthy || (len(only) == 0 || slices.Contains(only, p.kind)) && p.healthyLocked()
	}
	out := map[PathKind]int{}
	for _, p := range s.paths {
		if !p.isDead() && !p.unproven && !(healthy && p.failing) {
			out[p.kind]++
		}
	}
	return out
}

// healthyLocked says a path is live, proven and not failing. The session's lock is held.
func (p *path) healthyLocked() bool { return !p.isDead() && !p.unproven && !p.failing }

// HealthyPath reports whether a proven path of the kind carries now: live and not failing.
func (s *Session) HealthyPath(kind PathKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if p.kind == kind && p.healthyLocked() {
			return true
		}
	}
	return false
}

// Usable reports whether the session has a path of the kind that may yet carry: live and not
// failing, proven or waiting for its proof.
func (s *Session) Usable(kind PathKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if p.kind == kind && !p.isDead() && !p.failing {
			return true
		}
	}
	return false
}

// PreferPath makes a path the one this side sends on, if it is proven and not failing, and says whether it is now.
func (s *Session) PreferPath(id uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.paths[id]
	if p == nil || !p.healthyLocked() {
		return false
	}
	s.active = p
	return true
}

// PathsOfKind returns the IDs of the live paths of a kind.
func (s *Session) PathsOfKind(kind PathKind) []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []uint64
	for id, p := range s.paths {
		if !p.isDead() && p.kind == kind {
			out = append(out, id)
		}
	}
	return out
}

// healthyRelayLocked reports whether a relay path could take over now.
func (s *Session) healthyRelayLocked() bool {
	for _, p := range s.paths {
		if p.kind == PathRelay && !p.isDead() && !p.failing && !p.unproven {
			return true
		}
	}
	return false
}

// proveAccepted says whether a path the peer bound has to be proven before this side uses it: a
// direct path beside a live relay path. Nothing has come back on it yet as far as this side knows,
// and the relay path carries meanwhile. A node with no standby paths cannot keep both, and uses the
// new one at once (wire.md §8.6).
func (s *Session) proveAccepted(kind PathKind) bool {
	if kind != PathDirect || s.cfg.MaxStandby == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if p.kind == PathRelay && !p.isDead() {
			return true
		}
	}
	return false
}

// proofStep is the tick of an unproven path: it PINGs, and gives the path up when the proof did not
// come in time. It reports false for every other path.
func (s *Session) proofStep(p *path, now time.Time) bool {
	s.mu.Lock()
	if !p.unproven {
		s.mu.Unlock()
		return false
	}
	limit := s.cfg.Timers.ProveTimeout
	late := now.Sub(p.proofSince) >= limit
	ask := !late && !p.proving
	if ask {
		p.proving = true
	}
	wait := max(s.cfg.Timers.PongMin, 3*p.rtt)
	s.mu.Unlock()
	switch {
	case late:
		if s.AbandonPath(p.id, frame.CodeTimeout) != nil {
			s.failPath(p, fmt.Errorf("%w: a local path was not proven in %v", ErrPathFailed, limit))
		}
	case ask:
		go s.provePing(p, wait)
	}
	return true
}

// provePing sends one PING of a proof and counts its PONG; a PONG that does not come starts the
// count again.
func (s *Session) provePing(p *path, wait time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	_, err := s.ping(ctx, p)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	p.proving = false
	if err != nil {
		p.proofs = 0
		return
	}
	if p.proofs == 0 {
		p.proofFirst = now
	}
	p.proofs++
	if !p.unproven || p.proofs < provePongs || now.Sub(p.proofFirst) < s.cfg.Timers.ProveSpan || p.isDead() {
		return
	}
	p.unproven, p.failing = false, false
	if s.active == nil || preferred(p, s.active) {
		s.active = p
	}
}
