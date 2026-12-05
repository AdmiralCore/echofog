package session

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// BindCarrier binds one more carrier to the session with PATH_BIND (wire.md §8.2). It returns
// the new path ID. The caller owns c until this call; on any failure the carrier is closed.
func (e *Established) BindCarrier(ctx context.Context, c mux.Carrier, kind mux.PathKind) (uint64, error) {
	return e.bindCarrier(ctx, c, kind, false)
}

// BindCarrierActive binds one more carrier and makes it the active path before the standby trim.
// A network change uses it so a platform with no standby paths keeps the new carrier.
func (e *Established) BindCarrierActive(ctx context.Context, c mux.Carrier, kind mux.PathKind) (uint64, error) {
	return e.bindCarrier(ctx, c, kind, true)
}

func (e *Established) bindCarrier(ctx context.Context, c mux.Carrier, kind mux.PathKind, activate bool) (uint64, error) {
	if e == nil || e.Session == nil || c == nil {
		if c != nil {
			_ = c.Close()
		}
		return 0, fmt.Errorf("%w: no session or carrier", ErrConfig)
	}
	var (
		id  uint64
		err error
	)
	if activate {
		id, err = e.Session.BindPathActive(ctx, mux.NewGuard(c), kind)
	} else {
		id, err = e.Session.BindPath(ctx, mux.NewGuard(c), kind)
	}
	if err != nil {
		_ = c.Close()
		return 0, err
	}
	return id, nil
}

// AbandonPath tells the peer that a path is no longer used and closes it (wire.md §8.3). The
// last live path cannot be abandoned; closing the session ends it instead.
func (e *Established) AbandonPath(id, code uint64) error {
	if e == nil || e.Session == nil {
		return fmt.Errorf("%w: no session", ErrConfig)
	}
	return e.Session.AbandonPath(id, code)
}

// Paths returns the live path IDs and the active path.
func (e *Established) Paths() (ids []uint64, active uint64, ok bool) {
	if e == nil || e.Session == nil {
		return nil, 0, false
	}
	return e.Session.Paths()
}

// LivePaths returns the number of live paths of the session.
func (e *Established) LivePaths() int {
	ids, _, _ := e.Paths()
	return len(ids)
}

// HasFeature reports whether a feature was negotiated.
func (e *Established) HasFeature(id uint16) bool {
	return e != nil && e.Session != nil && e.Session.HasFeature(id)
}

// Pair is the key of the local carrier policy (H11, H15): one destination address and one SNI.
// Two carriers at most go to one pair; after a penalty the pair is backed off.
type Pair struct {
	Host string
	SNI  string
}

// PathPolicy is the local policy of client carriers (decisions.md, 2026-11-05, H11/H15; values
// are supplied by the network rules of T6.4):
//
//   - at most MaxPerPair concurrent carriers to one (address, SNI); further paths reuse the
//     existing session instead of opening a third carrier;
//   - after a penalty (handshake timeout or reset) an exponential backoff starts at BackoffBase
//     and doubles, capped at BackoffMax. Inside the window no new carrier is opened to the pair
//     and the uTLS profile is unchanged (the profile is not chosen here at all).
//
// A successful carrier resets the failure count. A change of the network ends pauses early, within
// limits (forgive.go).
type PathPolicy struct {
	max      int
	base     time.Duration
	maxDelay time.Duration
	clock    carrier.Clock

	online func() bool

	mu    sync.Mutex
	pairs map[Pair]*pairState
	net   forgiveState // the changes of the network (forgive.go)
}

type pairState struct {
	open     int
	failures int
	until    time.Time
	pass     bool // one attempt through the pause, given by Forgive

	failed   bool // a dial failed since the last one that succeeded
	single   bool // such a pair after a lifting: one attempt at a time until a dial succeeds
	out      int  // attempts that are out: taken and not yet resolved
	spent    bool // the attempt out took the pass of the last lifting
	refunded bool // an abandoned attempt gave the pass of the last lifting back

	punished time.Time     // when the last window was opened
	held     time.Duration // the longest pause while heldTill is ahead (HoldShort)
	heldTill time.Time
}

// PathPolicyConfig configures a PathPolicy. Zero values select the policy defaults.
type PathPolicyConfig struct {
	// MaxPerPair is the carrier limit of one (address, SNI) pair (default 2).
	MaxPerPair int
	// BackoffBase is the first backoff after a penalty (default 120 s).
	BackoffBase time.Duration
	// BackoffMax caps the exponential growth (default 30 min).
	BackoffMax time.Duration
	// Clock is the injectable time source (AD13); nil means the system clock.
	Clock carrier.Clock
	// Online says whether the device has a network now; nil means it always has.
	Online func() bool
}

// PathLimitError: another carrier to this pair would exceed the limit; the caller must reuse
// the existing session (multiplexing) or pick another address or carrier.
type PathLimitError struct {
	Pair  Pair
	Limit int
}

func (e *PathLimitError) Error() string {
	return fmt.Sprintf("session: carrier pair %q (SNI %q) is at its limit of %d carriers",
		e.Pair.Host, e.Pair.SNI, e.Limit)
}

// PathBackoffError: the pair is inside a penalty backoff window.
type PathBackoffError struct {
	Pair  Pair
	Until time.Time
}

func (e *PathBackoffError) Error() string {
	return fmt.Sprintf("session: carrier pair %q (SNI %q) is backed off until %s",
		e.Pair.Host, e.Pair.SNI, e.Until.Format(time.RFC3339))
}

// NewPathPolicy returns a policy with every zero value replaced by its default.
func NewPathPolicy(cfg PathPolicyConfig) *PathPolicy {
	p := &PathPolicy{
		max:      cfg.MaxPerPair,
		base:     cfg.BackoffBase,
		maxDelay: cfg.BackoffMax,
		clock:    cfg.Clock,
		online:   cfg.Online,
		pairs:    map[Pair]*pairState{},
	}
	if p.max <= 0 {
		p.max = 2
	}
	if p.base <= 0 {
		p.base = 120 * time.Second
	}
	if p.maxDelay <= 0 {
		p.maxDelay = 30 * time.Minute
	}
	if p.clock == nil {
		p.clock = systemClock{}
	}
	return p
}

// Acquire reserves a carrier slot for the pair. It fails with *PathBackoffError inside a
// penalty window and with *PathLimitError when the pair already has MaxPerPair carriers.
func (p *PathPolicy) Acquire(pair Pair) error {
	p.catchUp()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	now := p.clock.Now()
	if st.until.After(now) && !st.pass {
		return &PathBackoffError{Pair: pair, Until: st.until}
	}
	if st.single && st.out > 0 {
		return &PathLimitError{Pair: pair, Limit: 1}
	}
	if st.open >= p.max {
		return &PathLimitError{Pair: pair, Limit: p.max}
	}
	st.open++
	st.spent, st.pass = st.pass, false
	st.out++
	return nil
}

// Release returns a carrier slot without a penalty (a normal close or an abandoned path).
func (p *PathPolicy) Release(pair Pair) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state(pair).release()
}

// ReleaseOwed returns the slot of a failed attempt whose penalty is to wait, and reports whether it
// may wait. The pair counts as failed from this moment, so that a lifting that comes before the
// penalty gives it one attempt and no more. The one attempt a lifting gave such a pair may not wait:
// the freed slot would be a second attempt of the same window. Nothing is changed then, and the
// caller penalizes at once.
func (p *PathPolicy) ReleaseOwed(pair Pair) bool {
	p.catchUp()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	if st.single && st.spent {
		return false
	}
	st.release()
	st.failed = true
	return true
}

// Abandon returns the slot of an attempt that was given up without a result: its caller was
// cancelled, or it was a repair. What the last lifting gave it goes back to the pair, once for each
// lifting, so that a caller who keeps giving up does not try the pair over and over.
func (p *PathPolicy) Abandon(pair Pair) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	st.release()
	if st.spent && !st.refunded {
		st.pass, st.spent, st.refunded = true, false, true
	}
}

// Penalize returns the slot and starts (or extends) the exponential backoff of the pair. The
// penalty signal is a reset or a handshake timeout (H15).
func (p *PathPolicy) Penalize(pair Pair) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.penalizeLocked(pair)
}

func (p *PathPolicy) penalizeLocked(pair Pair) {
	st := p.state(pair)
	st.release()
	p.punish(st, false)
}

// PenalizeReleased is the penalty of a pair whose slot was already returned (a penalty may wait
// for the end of a dial run). It returns the end of the window.
//
// afterDrop is for a pair that served a node the user named: the node was reached there a moment
// ago, so the first dropPauses pauses are short, and a pair that still fails after them gets the
// ordinary backoff from its base. Such a pause never shortens a window that is already open.
func (p *PathPolicy) PenalizeReleased(pair Pair, afterDrop bool) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.punish(p.state(pair), afterDrop)
}

// punish counts one failure and opens its window. The caller holds p.mu.
func (p *PathPolicy) punish(st *pairState, afterDrop bool) time.Time {
	st.failures++
	st.failed = true
	now := p.clock.Now()
	st.punished = now
	if !afterDrop {
		st.until = now.Add(p.delay(st.failures))
		st.trim(now)
		return st.until
	}
	var d time.Duration
	if st.failures <= dropPauses {
		d = dropPauseBase << (st.failures - 1)
	} else {
		d = p.delay(st.failures - dropPauses)
	}
	if until := now.Add(d); until.After(st.until) {
		st.until = until
	}
	st.trim(now)
	return st.until
}

// trim cuts the window of a pair that is held short.
func (st *pairState) trim(now time.Time) {
	if !st.heldTill.After(now) {
		return
	}
	if end := st.punished.Add(st.held); st.until.After(end) {
		st.until = end
	}
}

func (st *pairState) release() {
	if st.open > 0 {
		st.open--
	}
	st.resolve()
}

func (st *pairState) resolve() {
	if st.out > 0 {
		st.out--
	}
}

// delay is the ordinary H15 backoff after the n-th failure in a row.
func (p *PathPolicy) delay(n int) time.Duration {
	d := p.base
	for i := 1; i < n; i++ {
		if d >= p.maxDelay/2 {
			return p.maxDelay
		}
		d *= 2
	}
	return min(d, p.maxDelay)
}

// The first pauses of a pair that served a node the user named: dropPauses of them, from
// dropPauseBase, doubling (2, 4 and 8 s).
const (
	dropPauses    = 3
	dropPauseBase = 2 * time.Second
)

// HoldShort keeps the pauses of a pair at most limit long for the next lasts: the window it is in
// and those that open meanwhile end no later than limit after the failure.
func (p *PathPolicy) HoldShort(pair Pair, limit, lasts time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	now := p.clock.Now()
	st.held, st.heldTill = limit, now.Add(lasts)
	st.trim(now)
}

// HoldFirst is HoldShort for a pair that has yet to work for the first time: the failures before do
// not count, so that the pauses that follow it start from the base again.
func (p *PathPolicy) HoldFirst(pair Pair, limit, lasts time.Duration) {
	p.mu.Lock()
	p.state(pair).failures = 0
	p.mu.Unlock()
	p.HoldShort(pair, limit, lasts)
}

// Succeeded clears the failure count after a carrier to the pair worked.
func (p *PathPolicy) Succeeded(pair Pair) {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	st.failures = 0
	st.until = time.Time{}
	st.pass = false
	st.failed, st.single, st.spent = false, false, false
	st.resolve()
}

// Backoff reports whether the pair is inside a penalty window and until when.
func (p *PathPolicy) Backoff(pair Pair) (time.Time, bool) {
	p.catchUp()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	return st.until, st.until.After(p.clock.Now())
}

// Open returns how many carriers of the pair the policy currently counts.
func (p *PathPolicy) Open(pair Pair) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state(pair).open
}

// MaxPerPair is the concurrent carrier limit of one pair (H11).
func (p *PathPolicy) MaxPerPair() int { return p.max }

func (p *PathPolicy) state(pair Pair) *pairState {
	st := p.pairs[pair]
	if st == nil {
		st = &pairState{}
		p.pairs[pair] = st
	}
	return st
}

// BindCarrierUnproven is BindCarrier for a path that carries nothing until it is proven (wire.md §8.6).
func (e *Established) BindCarrierUnproven(ctx context.Context, c mux.Carrier, kind mux.PathKind) (uint64, error) {
	if e == nil || e.Session == nil || c == nil {
		if c != nil {
			_ = c.Close()
		}
		return 0, fmt.Errorf("%w: no session or carrier", ErrConfig)
	}
	id, err := e.Session.BindPathUnproven(ctx, mux.NewGuard(c), kind)
	if err != nil {
		_ = c.Close()
		return 0, err
	}
	return id, nil
}
