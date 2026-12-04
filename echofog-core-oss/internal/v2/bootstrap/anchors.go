package bootstrap

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
)

// The signed list of anchors and the rotation record of a release key.
//
// The anchors travel in a list of their own: a list of entry nodes with a line it does not know is
// refused whole by an older build. The anchor list is signed like the list of entry nodes, under its
// own magic "EFAL2" and a zero byte; each line is
//
//	anchor NODE_HEX64 HS_HEX64 OPERATOR ASN ADDRESS [ADDRESS ...]
//
// where an ADDRESS is a bare address line of a list of entry nodes.
//
// A rotation record introduces a new release key:
//
//	"EFRK2" 0x00 | seq u64be | old akey | new akey | sig by old | sig by new
//
// Both signatures cover every byte before the first of them.
const (
	anchorMagic   = "EFAL2\x00"
	rotationMagic = "EFRK2\x00"
	anchorWord    = "anchor"

	// MaxAnchorEntries bounds the anchors of one list.
	MaxAnchorEntries = 256
	// MaxAnchorEntryAddrs bounds the addresses of one anchor.
	MaxAnchorEntryAddrs = 4
	// MaxOperatorID bounds an operator ID.
	MaxOperatorID = 32

	rotationSigned = len(rotationMagic) + 8 + 2*listKeyLen
	rotationLen    = rotationSigned + 2*listSigLen
)

// ListAnchor is one anchor of the official list.
type ListAnchor struct {
	Node     [32]byte
	HS       [32]byte
	Operator string
	// ASN is the number of the network of the anchor's hosting provider.
	ASN uint32
	// Addrs are address entries (kind KindAddr).
	Addrs []Entry
}

// AnchorList is a verified signed list of anchors.
type AnchorList struct {
	Seq      uint64
	NotAfter uint64
	Signer   keys.AKey
	Anchors  []ListAnchor
	Raw      []byte
}

// SealAnchorList signs an anchor list text with a release key.
func SealAnchorList(s *keys.Signer, seq, notAfter uint64, text string) ([]byte, error) {
	return sealSigned(anchorMagic, s, seq, notAfter, text)
}

// OpenAnchorList verifies raw against the release key set and parses its anchors. Whether seq is
// newer than the applied one is the caller's to check.
func OpenAnchorList(raw []byte, release []keys.AKey, now time.Time) (*AnchorList, error) {
	l, text, err := openSigned(anchorMagic, raw, release, now)
	if err != nil {
		return nil, err
	}
	out := &AnchorList{Seq: l.Seq, NotAfter: l.NotAfter, Signer: l.Signer, Raw: l.Raw}
	seen := map[[32]byte]bool{}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		a, err := parseAnchorLine(line)
		if err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", ErrList, i+1, err)
		}
		if seen[a.Node] || len(out.Anchors) == MaxAnchorEntries {
			return nil, fmt.Errorf("%w: line %d: an anchor named twice or more than %d anchors", ErrList, i+1, MaxAnchorEntries)
		}
		seen[a.Node] = true
		out.Anchors = append(out.Anchors, a)
	}
	return out, nil
}

func parseAnchorLine(line string) (ListAnchor, error) {
	var a ListAnchor
	f := strings.Fields(line)
	if len(line) > MaxLineBytes || len(f) < 6 || len(f) > 5+MaxAnchorEntryAddrs || f[0] != anchorWord {
		return a, errors.New("not an anchor line")
	}
	for i, to := range []*[32]byte{&a.Node, &a.HS} {
		b, err := hexN(f[1+i], 32)
		if err != nil {
			return a, err
		}
		copy(to[:], b)
	}
	if !validOperator(f[3]) {
		return a, errors.New("bad operator ID")
	}
	a.Operator = f[3]
	asn, err := strconv.ParseUint(f[4], 10, 32)
	if err != nil || asn == 0 {
		return a, errors.New("bad provider number")
	}
	a.ASN = uint32(asn)
	for _, addr := range f[5:] {
		e, err := parseAddress(addr)
		if err != nil {
			return a, err
		}
		if e.Kind != KindAddr {
			return a, errors.New("an anchor address names no device")
		}
		e.Line = addr
		a.Addrs = append(a.Addrs, e)
	}
	return a, nil
}

func validOperator(s string) bool {
	if len(s) < 1 || len(s) > MaxOperatorID {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Rotation introduces a new release key; both the old key and the new one signed it.
type Rotation struct {
	Seq uint64
	Old keys.AKey
	New keys.AKey
}

// SealRotation builds a rotation record signed by both keys.
func SealRotation(old, next *keys.Signer, seq uint64) ([]byte, error) {
	if old == nil || next == nil || seq == 0 || old.Public().Equal(next.Public()) {
		return nil, errors.New("bootstrap: a rotation needs two different keys and a seq")
	}
	out := make([]byte, 0, rotationLen)
	out = append(out, rotationMagic...)
	out = binary.BigEndian.AppendUint64(out, seq)
	for _, s := range []*keys.Signer{old, next} {
		if _, err := keys.ParseKind(s.Public(), keys.Ed25519); err != nil {
			return nil, fmt.Errorf("bootstrap: release key: %w", err)
		}
		out = append(out, s.Public()...)
	}
	signed := out[:rotationSigned]
	out = append(out, old.Sign(signed)...)
	return append(out, next.Sign(signed)...), nil
}

// OpenRotation verifies a rotation record whose old key is a current release key. Whether seq is newer
// than the applied rotation is the caller's to check.
func OpenRotation(raw []byte, release []keys.AKey) (*Rotation, error) {
	if len(raw) != rotationLen || string(raw[:len(rotationMagic)]) != rotationMagic {
		return nil, fmt.Errorf("%w: not a rotation record", ErrList)
	}
	p := len(rotationMagic)
	r := &Rotation{Seq: binary.BigEndian.Uint64(raw[p:])}
	p += 8
	for _, to := range []*keys.AKey{&r.Old, &r.New} {
		k, err := keys.ParseKind(append([]byte(nil), raw[p:p+listKeyLen]...), keys.Ed25519)
		if err != nil {
			return nil, fmt.Errorf("%w: key: %v", ErrList, err)
		}
		*to = k
		p += listKeyLen
	}
	if r.Seq == 0 || r.Old.Equal(r.New) {
		return nil, fmt.Errorf("%w: rotation without a seq or to the same key", ErrList)
	}
	trusted := false
	for _, k := range release {
		trusted = trusted || k.Equal(r.Old)
	}
	if !trusted {
		return nil, fmt.Errorf("%w: the old key is not a release key", ErrListSignature)
	}
	for i, k := range []keys.AKey{r.Old, r.New} {
		at := rotationSigned + i*listSigLen
		if err := keys.Verify(k, raw[:rotationSigned], raw[at:at+listSigLen]); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrListSignature, err)
		}
	}
	return r, nil
}
