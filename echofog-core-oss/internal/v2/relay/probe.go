package relay

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// The reachability probe (services.md §6.6): a node asks a relay it holds a session with to dial it
// back, and gets the outcome signed with the device key of the relay. The relay dials nothing but
// the public address it sees the asker at.

// Frame types of the reachability probe.
const (
	TypeReachProbe  uint64 = 0x49
	TypeReachEcho   uint64 = 0x4a
	TypeReachResult uint64 = 0x4b
)

const (
	// ProbeEvery is the least time between two probes of one node at a relay.
	ProbeEvery = 10 * time.Minute
	// ProbeDialTimeout bounds the dial back, ProbeTimeout the whole answer.
	ProbeDialTimeout = 10 * time.Second
	ProbeTimeout     = 15 * time.Second
	// maxProbes bounds the dials back at once, maxProbers the nodes remembered for ProbeEvery.
	maxProbes  = 4
	maxProbers = 4096
	nonceLen   = 16

	reachDomain = "echofog/relay2/reach-result\x00"
)

// ReachProbe is REACH_PROBE (A → R).
type ReachProbe struct {
	Addr  netip.AddrPort
	Nonce [16]byte
}

// ReachEcho is REACH_ECHO: on the session of the dial back R sends the nonce and A returns it.
type ReachEcho struct{ Nonce [16]byte }

// ReachResult is REACH_RESULT (R → A).
type ReachResult struct {
	Node  [32]byte // the node ID of R
	Addr  netip.AddrPort
	Nonce [16]byte
	OK    bool
	Time  uint64 // unix seconds of R
	Sig   []byte // by the device key of R
}

func nonceOf(typ protowire.Type, s []byte, into *[16]byte) error {
	if typ != protowire.BytesType || len(s) != nonceLen {
		return malformed("nonce")
	}
	*into = [16]byte(s)
	return nil
}

func addrOf(typ protowire.Type, s []byte, into *netip.AddrPort) (err error) {
	if typ != protowire.BytesType {
		return malformed("addr")
	}
	if *into, err = frame.ParseObservedAddr(s); err != nil {
		return malformed("addr")
	}
	return nil
}

// Append encodes the probe.
func (p ReachProbe) Append(b []byte) []byte {
	return putBytes(putBytes(b, 1, addrBytes(p.Addr)), 2, p.Nonce[:])
}

// ParseReachProbe decodes REACH_PROBE; an address and a nonce are required.
func ParseReachProbe(b []byte) (p ReachProbe, err error) {
	var nonce bool
	err = walk(b, func(num protowire.Number, typ protowire.Type, _ uint64, s []byte) error {
		switch num {
		case 1:
			return addrOf(typ, s, &p.Addr)
		case 2:
			nonce = true
			return nonceOf(typ, s, &p.Nonce)
		}
		return nil
	})
	if err == nil && (!p.Addr.IsValid() || !nonce) {
		err = malformed("probe")
	}
	return p, err
}

// Append encodes the echo.
func (e ReachEcho) Append(b []byte) []byte { return putBytes(b, 1, e.Nonce[:]) }

// ParseReachEcho decodes REACH_ECHO.
func ParseReachEcho(b []byte) (e ReachEcho, err error) {
	var nonce bool
	err = walk(b, func(num protowire.Number, typ protowire.Type, _ uint64, s []byte) error {
		if num != 1 {
			return nil
		}
		nonce = true
		return nonceOf(typ, s, &e.Nonce)
	})
	if err == nil && !nonce {
		err = malformed("echo")
	}
	return e, err
}

func (r ReachResult) body(b []byte) []byte {
	b = putBytes(b, 1, r.Node[:])
	b = putBytes(b, 2, addrBytes(r.Addr))
	b = putBytes(b, 3, r.Nonce[:])
	b = putBool(b, 4, r.OK)
	return putUint(b, 5, r.Time)
}

// Signed is what the signature covers.
func (r ReachResult) Signed() []byte { return r.body([]byte(reachDomain)) }

// Append encodes the result.
func (r ReachResult) Append(b []byte) []byte { return putBytes(r.body(b), 6, r.Sig) }

// ParseReachResult decodes REACH_RESULT.
func ParseReachResult(b []byte) (r ReachResult, err error) {
	err = walk(b, func(num protowire.Number, typ protowire.Type, v uint64, s []byte) (e error) {
		switch num {
		case 1:
			var id []byte
			if id, e = id32(typ, s, "node"); e == nil {
				r.Node = [32]byte(id)
			}
		case 2:
			e = addrOf(typ, s, &r.Addr)
		case 3:
			e = nonceOf(typ, s, &r.Nonce)
		case 4:
			r.OK, e = flag(typ, v, "ok")
		case 5:
			r.Time, e = u64(typ, v, "time")
		case 6:
			r.Sig = append([]byte(nil), s...)
		}
		return e
	})
	return r, err
}

// Verify checks the signature against the device key of the relay.
func (r ReachResult) Verify(device keys.AKey) error { return keys.Verify(device, r.Signed(), r.Sig) }

// Probe asks the relay behind open to dial the caller back. The caller checks the signature.
func Probe(ctx context.Context, open func(context.Context) (*mux.Stream, error), p ReachProbe) (ReachResult, error) {
	st, err := open(ctx)
	if err != nil {
		return ReachResult{}, err
	}
	defer func() { _ = st.Close() }()
	st.SetLimiter(limiter())
	stop := context.AfterFunc(ctx, func() { st.Reset(frame.CodeTimeout) })
	defer stop()
	if err := st.WriteFrame(TypeReachProbe, 0, p.Append(nil)); err != nil {
		return ReachResult{}, err
	}
	f, err := readFrameTimeout(st, ProbeTimeout)
	if err != nil {
		return ReachResult{}, fmt.Errorf("relay: waiting for REACH_RESULT: %w", err)
	}
	if f.Type != TypeReachResult {
		return ReachResult{}, ErrProtocol
	}
	r, err := ParseReachResult(f.Payload)
	if err != nil || r.Addr != p.Addr || r.Nonce != p.Nonce {
		return ReachResult{}, errors.Join(ErrProtocol, err)
	}
	return r, nil
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

// PublicAddr reports whether a is an address of the open internet.
func PublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !carrierNAT.Contains(a)
}

// admitProbe takes a place for one dial back of node; done gives it back.
func (s *Server) admitProbe(node [32]byte) (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clk.Now()
	for n, at := range s.probers {
		if now.Sub(at) >= ProbeEvery {
			delete(s.probers, n)
		}
	}
	if _, again := s.probers[node]; again || s.probing >= maxProbes || len(s.probers) >= maxProbers {
		return nil, false
	}
	if s.probers == nil {
		s.probers = map[[32]byte]time.Time{}
	}
	s.probers[node] = now
	s.probing++
	return func() {
		s.mu.Lock()
		s.probing--
		s.mu.Unlock()
	}, true
}

// handleProbe dials the asker back. The target is the address the relay sees the asker at, never
// one of its own choosing, and only a public one: a relay must not be pointed at others or into the
// network it stands in.
func (s *Server) handleProbe(ctx context.Context, p Peer, st *mux.Stream, r ReachProbe) {
	to := r.Addr.Addr().Unmap()
	if r.Addr.Port() == 0 || !PublicAddr(to) || to != p.Remote.Addr().Unmap() {
		st.Reset(frame.CodeRefused)
		return
	}
	done, ok := s.admitProbe(p.Node)
	if !ok {
		st.Reset(frame.CodeOverloaded) // not yet: the asker may ask again later
		return
	}
	defer done()
	dctx, cancel := context.WithTimeout(ctx, ProbeDialTimeout)
	defer cancel()
	res := ReachResult{Node: s.cfg.Self, Addr: r.Addr, Nonce: r.Nonce, OK: s.cfg.Reach(dctx, p, r.Addr, r.Nonce),
		Time: uint64(s.clk.Now().Unix())}
	sig, err := s.cfg.Sign(res.Signed())
	if err != nil {
		st.Reset(frame.CodeRefused)
		return
	}
	res.Sig = sig
	_ = st.WriteFrame(TypeReachResult, 0, res.Append(nil))
	_ = st.Close()
}

// SendEcho is R's side of the dial back: it sends the nonce on st and waits for it to come back.
func SendEcho(ctx context.Context, st *mux.Stream, nonce [16]byte) error {
	st.SetLimiter(limiter())
	stop := context.AfterFunc(ctx, func() { st.Reset(frame.CodeTimeout) })
	defer stop()
	defer func() { _ = st.Close() }()
	if err := st.WriteFrame(TypeReachEcho, 0, ReachEcho{nonce}.Append(nil)); err != nil {
		return err
	}
	f, err := readFrameTimeout(st, ProbeDialTimeout)
	if err != nil {
		return err
	}
	e, err := ParseReachEcho(f.Payload)
	if f.Type != TypeReachEcho || err != nil || e.Nonce != nonce {
		return ErrProtocol
	}
	return nil
}

// AnswerEcho is A's side: it returns the nonce of a probe of its own that waits, and no other.
func AnswerEcho(st *mux.Stream, first frame.Frame, waiting func([16]byte) bool) {
	e, err := ParseReachEcho(first.Payload)
	if err != nil || !waiting(e.Nonce) {
		st.Reset(frame.CodeRefused)
		return
	}
	_ = st.WriteFrame(TypeReachEcho, 0, e.Append(nil))
	_ = st.Close()
}
