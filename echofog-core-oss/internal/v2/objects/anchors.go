package objects

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// ErrOldSeq reports an anchors object older than the one already known.
var ErrOldSeq = errors.New("objects: older than the known object")

// Operator classes of an anchor.
const (
	OperatorOurs      uint32 = 1
	OperatorVolunteer uint32 = 2
)

// Bounds of an anchors object.
const (
	MaxAnchors       = 2
	MaxAnchorAddrs   = 4
	MaxAnchorsObject = 640
	maxAnchorHost    = 253
)

// Anchor is one mailbox relay an account receives mail on.
type Anchor struct {
	Node [32]byte
	HS   [32]byte // Noise static key
	// MaskKey is the mask key of the addresses: each names it by mask index 1.
	MaskKey  [32]byte
	Addrs    []*pb.Addr
	Operator uint32
}

// Anchors is a verified echofog/anchors/1 object, signed by the account key.
type Anchors struct {
	Env      *Envelope
	Account  keys.AKey
	NodeID   [32]byte
	Seq      uint64
	NotAfter uint64
	List     []Anchor
}

// VerifyAnchors verifies an anchors object: the signature, the lifetime, the bounds, and that it is
// not older than knownSeq (zero: none is known). The caller checks that the account is the one it
// asked about.
func VerifyAnchors(b []byte, now time.Time, knownSeq uint64) (*Anchors, error) {
	a, err := verifyAnchorsAt(b, &now)
	if err != nil {
		return nil, err
	}
	if a.Seq < knownSeq {
		return nil, ErrOldSeq
	}
	return a, nil
}

func verifyAnchorsAt(b []byte, now *time.Time) (*Anchors, error) {
	e, err := verifyAt(b, now)
	if err != nil {
		return nil, err
	}
	if err := expectLabel(e, LabelAnchors); err != nil {
		return nil, err
	}
	body := &pb.Anchors{}
	if err := unmarshalCanonical(e.Body, body); err != nil {
		return nil, err
	}
	if n := len(body.GetAnchors()); n < 1 || n > MaxAnchors {
		return nil, invalid("%d anchors", n)
	}
	out := &Anchors{Env: e, Account: e.Signer, NodeID: e.Signer.ID(), Seq: e.Seq, NotAfter: e.NotAfter}
	for i, p := range body.GetAnchors() {
		a, err := parseAnchor(p)
		if err != nil {
			return nil, invalid("anchor %d: %v", i, err)
		}
		for _, other := range out.List {
			if other.Node == a.Node {
				return nil, invalid("anchor %d: listed twice", i)
			}
		}
		out.List = append(out.List, a)
	}
	return out, nil
}

func parseAnchor(p *pb.Anchor) (Anchor, error) {
	a := Anchor{Addrs: p.GetAddrs(), Operator: p.GetOperator()}
	if len(p.GetNode()) != 32 || [32]byte(p.GetNode()) == ([32]byte{}) {
		return a, errors.New("no node ID")
	}
	copy(a.Node[:], p.GetNode())
	for _, k := range []struct {
		raw []byte
		to  *[32]byte
	}{{p.GetHsKey(), &a.HS}, {p.GetMaskKey(), &a.MaskKey}} {
		key, err := keys.ParseKind(k.raw, keys.X25519)
		if err != nil {
			return a, err
		}
		copy(k.to[:], key[1:])
	}
	if a.Operator != OperatorOurs && a.Operator != OperatorVolunteer {
		return a, errors.New("unknown operator class")
	}
	if n := len(a.Addrs); n < 1 || n > MaxAnchorAddrs {
		return a, errors.New("wrong number of addresses")
	}
	for _, d := range a.Addrs {
		host, url := d.GetHost(), d.GetUrl()
		switch {
		case d.GetSuite() == 0:
			return a, errors.New("address without a suite")
		case len(host) > maxAnchorHost || (host == "") == (url == ""):
			return a, errors.New("address needs a host or a url")
		case host != "" && (d.GetPort() == 0 || d.GetPort() > 65535):
			return a, errors.New("bad port")
		case d.GetMask() != 1:
			return a, errors.New("an address names the mask key of its anchor")
		}
	}
	return a, nil
}

// SealAnchors encodes and signs an anchors object with the account key.
func SealAnchors(account *keys.Signer, seq, notAfter uint64, list []Anchor) ([]byte, error) {
	body := &pb.Anchors{}
	for _, a := range list {
		body.Anchors = append(body.Anchors, &pb.Anchor{Node: a.Node[:], HsKey: keys.New(keys.X25519, a.HS[:]),
			MaskKey: keys.New(keys.X25519, a.MaskKey[:]), Addrs: a.Addrs, Operator: a.Operator})
	}
	b, err := Marshal(body)
	if err != nil {
		return nil, err
	}
	env, err := Seal(LabelAnchors, account, seq, notAfter, b)
	if err != nil {
		return nil, err
	}
	if _, err := verifyAnchorsAt(env, nil); err != nil {
		return nil, err
	}
	return env, nil
}
