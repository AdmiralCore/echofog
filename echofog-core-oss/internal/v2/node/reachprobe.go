package node

// Whether this node is reached from outside (services.md §6.6, K10): a node asks an anchor to dial
// it back; a server that relays does so.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// ErrNotReached: the anchor asked says it cannot reach the address.
var ErrNotReached = errors.New("node: the node is not reached from outside")

// errBadReachResult is a result that does not carry the signature of the anchor asked, or is old.
var errBadReachResult = errors.New("node: the answer to the reachability probe does not verify")

// ProbeReach asks the anchor to dial this node back at addr, a public address of its own, and
// takes the answer only with the signature of that anchor.
func (r *Runtime) ProbeReach(ctx context.Context, anchor DeviceID, addr netip.AddrPort, opt DialOpt) error {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:]) // crypto/rand does not fail
	r.reachWaiting.Store(nonce, true)
	defer r.reachWaiting.Delete(nonce)
	var card *objects.Card
	res, err := relay.Probe(ctx, func(ctx context.Context) (*mux.Stream, error) {
		p, st, err := r.Open(ctx, anchor, service.Relay, opt)
		card = p.Card
		return st, err
	}, relay.ReachProbe{Addr: addr, Nonce: nonce})
	if err != nil {
		return fmt.Errorf("node: reachability probe: %w", err)
	}
	if card == nil || res.Node != card.NodeID || res.Verify(card.DeviceKey) != nil {
		return errBadReachResult
	}
	if age := r.clock.Now().Sub(time.Unix(int64(res.Time), 0)); age.Abs() > objects.ClockSkew*time.Second {
		return errBadReachResult
	}
	if !res.OK {
		return ErrNotReached
	}
	return nil
}

// answerReach takes the REACH_ECHO of an anchor that dialed back.
func (r *Runtime) answerReach(_ context.Context, _ relay.Peer, st *mux.Stream, first frame.Frame) {
	relay.AnswerEcho(st, first, func(nonce [16]byte) bool {
		_, ok := r.reachWaiting.Load(nonce)
		return ok
	})
}

// reachBack is the anchor's dial back: a session of its own, under a throwaway identity, to the
// device of the asking session at addr over noise3, and the nonce there and back.
func (r *Runtime) reachBack(ctx context.Context, p relay.Peer, addr netip.AddrPort, nonce [16]byte) bool {
	asker := r.sessionBySID(p.SID)
	if asker == nil || asker.Peer == nil {
		return false
	}
	card, err := objects.VerifyCard(asker.Peer.Raw, r.carrierClock.Now())
	if err != nil || len(card.Body.GetMaskKeys()) == 0 {
		return false
	}
	device := DeviceID(card.DeviceID)
	tw, err := identity.NewThrowaway()
	if err != nil {
		return false
	}
	defer tw.Destroy()
	local, err := r.throwawayLocal(ctx, tw)
	if err != nil {
		return false
	}
	local.Suites = []uint16{handshake.SuiteXK} // keyed by the card of the asking session
	var opt DialOpt
	if r.reachDialHook != nil {
		opt = r.reachDialHook(addr)
	}
	at := &pb.Addr{Suite: objects.SuiteNoise3, Host: addr.Addr().Unmap().String(), Port: uint32(addr.Port()), Mask: 1}
	// the node asked for this noise3 dial itself: the rule of a border is not about it
	opt.Local, opt.Card, opt.ExpectedDeviceID, opt.Explicit = &local, card, &device, true
	opt.Attempts = []carrier.Attempt{{Kind: carrier.AttemptCarrier, Suite: at.Suite, Addr: at}}
	est, err := r.dial(ctx, card, local, opt, nil)
	if err != nil {
		r.log.Debug("node: dial back", "err", err)
		return false
	}
	defer func() { _ = est.Session.Close() }()
	if est.Peer == nil || est.Unverified {
		return false
	}
	openSvc := r.openSvc
	if openSvc == nil {
		openSvc = service.Open
	}
	st, err := openSvc(ctx, est.Session, r.services.Policy(toChoices(est.Services)), service.Relay)
	if err != nil {
		return false
	}
	return relay.SendEcho(ctx, st, nonce) == nil
}
