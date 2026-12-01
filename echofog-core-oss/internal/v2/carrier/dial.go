package carrier

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// Happy-eyeballs timing (wire.md §1 rule 5): the second attempt starts after
// 300 ms + uniform(0, 200) ms, or immediately when the first attempt fails.
const (
	secondAttemptDelay  = 300 * time.Millisecond
	secondAttemptJitter = 200 * time.Millisecond
)

var (
	// ErrNeedRelay means the plan has no direct carrier attempt: the link must go through a
	// relay (wire.md §1 D21 rule 4).
	ErrNeedRelay = errors.New("carrier: no direct suite, relay required")
	// ErrNoDialer means a suite has no registered Dialer. Registration is a startup action, so
	// this is a wiring error rather than a network failure.
	ErrNoDialer = errors.New("carrier: no dialer registered for suite")
)

// DialConfig configures Dial. The zero value is usable: it uses the default registry, the system
// clock, the specification's jitter and no memory.
type DialConfig struct {
	// Registry to look dialers up in; nil means DefaultRegistry.
	Registry *Registry
	// Clock is the injectable time source (AD13); nil means the system clock.
	Clock Clock
	// Jitter returns the uniform 0..200 ms part of the second-attempt delay. Nil means the
	// package default. Tests inject a fixed value.
	Jitter func() time.Duration
	// Memory, when set, reorders attempts by the suite that last worked and records the winner.
	Memory *Memory
	// Narrow and NetworkID (T3.12): a marked network does not try noise3; a noise3 attempt that
	// stays silent for NoAnswerAfter while another suite wins marks the network.
	Narrow    *NarrowPath
	NetworkID func() string
	// UDP (SURV-2), when set, learns from every attempt outcome: a UDP carrier that fails while
	// a TCP carrier wins is evidence that the network drops UDP; a UDP success clears the mark.
	UDP *UDPBlock
	// Life, when set, is the life of whoever dials. A UDP attempt left to run on past its dial
	// (see Dial) ends with it at the latest: nothing keeps dialing for a node that stopped, and
	// such an end says nothing about the network.
	Life context.Context
}

// DialTimeout is the carrier dial timeout of wire.md §10 (QUIC 4 s, TCP 6 s, ws2 8 s). Unknown
// suites have no specification timeout and are bounded by ctx only.
func DialTimeout(suite uint32) time.Duration {
	switch suite {
	case objects.SuiteNoise3, objects.SuiteReality2QUIC:
		return 4 * time.Second
	case objects.SuiteReality2TCP:
		return 6 * time.Second
	case objects.SuiteWS2:
		return 8 * time.Second
	}
	return 0
}

// handshakeRTTs is how many round trips of the measured path a handshake may take: the answer to the
// first flight, the client's last flight, and the retransmissions that one lost packet costs.
const handshakeRTTs = 8

// maxHandshake caps the limit of a very slow path.
const maxHandshake = 20 * time.Second

// HandshakeLimit is the time limit of one attempt once the round trip of the path is known (SURV-15):
// never less than DialTimeout, and handshakeRTTs round trips when that is longer, up to maxHandshake.
// An unknown suite has none of its own.
func HandshakeLimit(suite uint32, rtt time.Duration) time.Duration {
	base := DialTimeout(suite)
	if base == 0 || rtt <= 0 {
		return base
	}
	return min(max(base, handshakeRTTs*rtt), maxHandshake)
}

func defaultJitter() time.Duration {
	return time.Duration(mrand.Int64N(int64(secondAttemptJitter)))
}

// Dial races the direct carrier attempts with happy eyeballs and returns the first carrier that
// connects. Attempts after the first start after the specification delay, or immediately when an
// earlier attempt fails; the first success wins and every other in-flight carrier is closed.
//
// Relay attempts are skipped; a plan with no direct attempt returns ErrNeedRelay.
func Dial(ctx context.Context, req DialRequest, attempts []Attempt, cfg DialConfig) (mux.Carrier, Attempt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	atts := make([]Attempt, 0, len(attempts))
	for _, a := range attempts {
		if a.Kind == AttemptCarrier && a.Addr != nil {
			atts = append(atts, a)
		}
	}
	if len(atts) == 0 {
		return nil, Attempt{}, ErrNeedRelay
	}
	if cfg.Memory != nil {
		atts = cfg.Memory.prefer(ctx, atts)
	}
	netID := ""
	if cfg.NetworkID != nil && (cfg.Narrow != nil || cfg.UDP != nil) {
		netID = cfg.NetworkID()
	}
	if cfg.Narrow != nil && cfg.NetworkID != nil {
		if req.Narrow == nil {
			req.Narrow, req.NetworkID = cfg.Narrow, cfg.NetworkID
		}
		atts = dropNoise3OnNarrow(atts, cfg.Narrow, netID)
	}
	registry := cfg.Registry
	if registry == nil {
		registry = defaultRegistry
	}
	clock := cfg.Clock
	if clock == nil {
		clock = systemClock{}
	}
	jitter := cfg.Jitter
	if jitter == nil {
		jitter = defaultJitter
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type outcome struct {
		c mux.Carrier
		a Attempt
		e error
		i int
	}
	// out is unbuffered so a late dial result can choose winnerCh instead of leaking a carrier.
	out := make(chan outcome)
	winnerCh := make(chan struct{})
	var winnerOnce sync.Once
	// udpAnswered remembers that a UDP carrier got through in this race: another UDP attempt that
	// then runs out its deadline is slower, not evidence that the network cuts UDP.
	var udpAnswered atomic.Bool
	// tcpWon is set when a TCP carrier won the race: a UDP attempt the winner left behind then
	// reports about the network. A dial the caller abandoned (or that failed another way) says
	// nothing, so its leftover attempt is not counted.
	var tcpWon atomic.Bool
	// accountLate records an outcome the race did not consume because it arrived after the winner.
	// A UDP attempt left behind by a TCP win reaches its own deadline and reports here: an answer
	// means the network does not cut UDP, a timeout is the evidence a fast TCP win used to hide
	// (SURV-2 fix2, finding 1).
	accountLate := func(o outcome) {
		if cfg.UDP == nil || !isUDP(o.a.Suite) || lifeOver(cfg.Life) {
			return
		}
		if o.e == nil {
			udpAnswered.Store(true)
			cfg.UDP.NoteUDPSuccess(netID)
			return
		}
		if !tcpWon.Load() || udpAnswered.Load() || errors.Is(o.e, ErrNoDialer) {
			return
		}
		cfg.UDP.NoteFailure(netID)
	}
	stopAll := func() {
		winnerOnce.Do(func() { close(winnerCh) })
		cancel()
	}
	defer stopAll()

	deliver := func(o outcome) {
		if o.c == nil {
			select {
			case out <- o:
			case <-winnerCh:
				accountLate(o)
			}
			return
		}
		select {
		case out <- o:
		case <-winnerCh:
			_ = o.c.Close()
			accountLate(o)
		}
	}

	started := 0
	done := 0
	// T3.12: when each attempt began and whether it has finished, to tell a silent noise3 from a
	// slow one when another suite wins.
	startedAt := make([]time.Time, len(atts))
	finished := make([]bool, len(atts))
	var errs []error
	var timer Timer
	timerFor := -1
	timerCh := make(chan struct{}, 1)

	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		timerFor = -1
	}
	defer stopTimer()

	schedule := func(i int) {
		timerFor = i
		timer = clock.AfterFunc(secondAttemptDelay+jitter(), func() {
			select {
			case timerCh <- struct{}{}:
			default:
			}
		})
	}

	startAttempt := func(i int) {
		started++
		startedAt[i] = clock.Now()
		a := atts[i]
		// A UDP attempt is not canceled when a TCP carrier wins: the network that silently drops
		// UDP shows itself only at the carrier's own deadline (SURV-2 fix2, finding 1). It runs to
		// that deadline in the background, without holding the dial, and deliver accounts its
		// outcome. Everything else is canceled by the race as before.
		base := runCtx
		if cfg.UDP != nil && isUDP(a.Suite) {
			base = context.WithoutCancel(ctx)
		}
		go func() {
			d, ok := registry.DialerFor(a.Suite)
			if !ok {
				deliver(outcome{a: a, i: i, e: fmt.Errorf("%w: suite %d", ErrNoDialer, a.Suite)})
				return
			}
			dctx, dcancel := context.WithCancel(base)
			defer dcancel()
			if cfg.Life != nil {
				defer context.AfterFunc(cfg.Life, dcancel)()
			}
			var timedOut atomic.Bool
			r := req
			r.Addr = a.Addr
			if timeout := DialTimeout(a.Suite); timeout > 0 {
				started := clock.Now()
				var tmu sync.Mutex
				stopped := false
				fire := func() {
					timedOut.Store(true)
					dcancel()
				}
				tm := clock.AfterFunc(timeout, fire)
				defer func() {
					tmu.Lock()
					stopped = true
					tm.Stop()
					tmu.Unlock()
				}()
				// A dialer that measured the round trip of the path may stretch the limit (SURV-15).
				r.OnRTT = func(rtt time.Duration) {
					limit := HandshakeLimit(a.Suite, rtt)
					tmu.Lock()
					defer tmu.Unlock()
					if stopped || limit <= timeout {
						return
					}
					tm.Stop()
					if left := limit - clock.Now().Sub(started); left > 0 {
						tm = clock.AfterFunc(left, fire)
					} else {
						fire()
					}
				}
			}
			c, err := d.Dial(dctx, r)
			dcancel()
			if err != nil {
				switch {
				case timedOut.Load() && ctx.Err() == nil && runCtx.Err() == nil:
					err = fmt.Errorf("carrier: suite %d dial timeout: %w", a.Suite, context.DeadlineExceeded)
				case ctx.Err() != nil:
					err = ctx.Err()
				default:
					err = fmt.Errorf("carrier: suite %d: %w", a.Suite, err)
				}
				deliver(outcome{a: a, i: i, e: err})
				return
			}
			deliver(outcome{c: c, a: a, i: i})
		}()
	}

	// Arm the second attempt before starting the first, so a failure can only make it earlier.
	if len(atts) > 1 {
		schedule(1)
	}
	startAttempt(0)

	for {
		select {
		case <-ctx.Done():
			return nil, Attempt{}, ctx.Err()

		case <-timerCh:
			i := timerFor
			stopTimer()
			if i >= 0 && i < len(atts) && i >= started {
				startAttempt(i)
				if started < len(atts) {
					schedule(started)
				}
			}

		case o := <-out:
			if err := ctx.Err(); err != nil {
				if o.c != nil {
					_ = o.c.Close()
				}
				return nil, Attempt{}, err
			}
			finished[o.i] = true
			if o.e == nil {
				// SURV-2: the race itself is the evidence. A UDP success clears the mark. A UDP
				// attempt that is still in the race when TCP wins is not canceled and not counted
				// here: it reports its own outcome at its deadline (accountLate).
				if cfg.UDP != nil {
					if isUDP(o.a.Suite) {
						udpAnswered.Store(true)
						cfg.UDP.NoteUDPSuccess(netID)
					} else {
						tcpWon.Store(true)
						cfg.UDP.NoteTCPSuccess(netID, peerID(req.Card, o.a.Addr))
					}
				}
				if cfg.Narrow != nil && o.a.Suite != objects.SuiteNoise3 {
					for j, a := range atts {
						if a.Suite == objects.SuiteNoise3 && !startedAt[j].IsZero() && !finished[j] &&
							clock.Now().Sub(startedAt[j]) >= NoAnswerAfter {
							cfg.Narrow.NoteNoise3Silent(netID, peerHost(o.a.Addr))
							break
						}
					}
				}
				stopTimer()
				stopAll()
				if cfg.Memory != nil {
					// Best effort: failing to remember the winning suite must not fail a dial.
					_ = cfg.Memory.Remember(ctx, AddressKey(o.a.Addr), o.a.Suite)
				}
				return o.c, o.a, nil
			}
			done++
			errs = append(errs, o.e)
			if cfg.UDP != nil && isUDP(o.a.Suite) && !errors.Is(o.e, ErrNoDialer) {
				cfg.UDP.NoteFailure(netID)
			}
			if started < len(atts) {
				stopTimer()
				startAttempt(started)
				if started < len(atts) {
					schedule(started)
				}
				continue
			}
			if done == len(atts) {
				return nil, Attempt{}, fmt.Errorf("carrier: all %d attempts failed: %w",
					len(atts), errors.Join(errs...))
			}
		}
	}
}

// lifeOver says the owner of a dial has ended (DialConfig.Life).
func lifeOver(life context.Context) bool { return life != nil && life.Err() != nil }

// dropNoise3OnNarrow removes the noise3 attempts on a network marked as a narrow path, as long as
// another attempt remains (T3.12).
func dropNoise3OnNarrow(atts []Attempt, n *NarrowPath, netID string) []Attempt {
	if !n.Marked(netID) {
		return atts
	}
	out := make([]Attempt, 0, len(atts))
	for _, a := range atts {
		if a.Suite != objects.SuiteNoise3 {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return atts
	}
	return out
}

// peerID names the peer an outcome is counted against. With a signed card it is the card's
// DeviceID: IPv4 and IPv6 (or a name and its IP) of one node are one peer, not two (SURV-2, M3).
// Without a card, the host is the best identity available.
func peerID(card *objects.Card, a *pb.Addr) string {
	if card != nil {
		return "device:" + hex.EncodeToString(card.DeviceID[:])
	}
	return peerHost(a)
}

// peerHost is the host of an attempt's address: the peer a silent noise3 is counted against.
func peerHost(a *pb.Addr) string {
	key := AddressKey(a)
	if key == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(key)
	if err != nil {
		return key
	}
	return host
}
