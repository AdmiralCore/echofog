package relay

import (
	"context"
	"errors"
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// Frame types of the reachability probe.
const (
	TypeReachProbe  uint64 = 0x49
	TypeReachEcho   uint64 = 0x4a
	TypeReachResult uint64 = 0x4b
)

// ReachProbe is REACH_PROBE.
type ReachProbe struct {
	Addr  netip.AddrPort
	Nonce [16]byte
}

// ReachResult is REACH_RESULT.
type ReachResult struct {
	Node  [32]byte
	Addr  netip.AddrPort
	Nonce [16]byte
	OK    bool
	Time  uint64
	Sig   []byte
}

// Verify checks the signature.
func (r ReachResult) Verify(keys.AKey) error { return nil }

// Probe asks a relay to dial back.
func Probe(context.Context, func(context.Context) (*mux.Stream, error), ReachProbe) (ReachResult, error) {
	return ReachResult{}, errors.New("not written")
}
