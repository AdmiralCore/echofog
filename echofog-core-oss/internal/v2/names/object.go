package names

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

const (
	// Term is how long a name is held from its newest claim.
	Term = 180 * 24 * time.Hour
	// A record lives 7 days; it is signed for a little less, so that a reader whose clock is behind
	// does not find its lifetime too long.
	recordLife = 7*24*time.Hour - 10*time.Minute
)

var errBadObject = errors.New("names: bad object")

// Claim is a verified name claim.
type Claim struct {
	Env     *objects.Envelope
	Account keys.AKey
	Body    *objpb.NameClaim
}

// Record is a verified name record.
type Record struct {
	Claim          *Claim
	Since, Checked uint64
}

// SealClaim signs a claim with the account key.
func SealClaim(account *keys.Signer, body *objpb.NameClaim) ([]byte, error) {
	b, err := objects.Marshal(body)
	if err != nil {
		return nil, err
	}
	issued := body.GetIssued()
	return objects.Seal(objects.LabelNameClaim, account, issued, issued+uint64(Term/time.Second), b)
}

// OpenClaim verifies a claim's signature and that it lives no longer than a name is held. The
// lifetime is counted from issued, not from the reader's clock; whether issued is acceptable is the
// reader's own rule.
func OpenClaim(raw []byte) (*Claim, error) {
	e, err := objects.Parse(raw)
	if err != nil {
		return nil, err
	}
	if e.Label != objects.LabelNameClaim {
		return nil, objects.ErrWrongLabel
	}
	body := &objpb.NameClaim{}
	if err := proto.Unmarshal(e.Body, body); err != nil {
		return nil, errBadObject
	}
	if body.GetIssued() == 0 || body.GetIssued() >= 1<<40 {
		return nil, errBadObject
	}
	if _, err := objects.Verify(raw, time.Unix(int64(body.GetIssued()), 0)); err != nil {
		return nil, err
	}
	return &Claim{Env: e, Account: e.Signer, Body: body}, nil
}

// SealRecord signs the record of a claim with the names key.
func SealRecord(key *keys.Signer, claim []byte, since uint64, now time.Time) ([]byte, error) {
	if _, err := OpenClaim(claim); err != nil {
		return nil, err
	}
	b, err := objects.Marshal(&objpb.NameRecord{Claim: claim, Since: since, Checked: uint64(now.Unix())})
	if err != nil {
		return nil, err
	}
	return objects.Seal(objects.LabelNameRecord, key, uint64(now.Unix()), uint64(now.Add(recordLife).Unix()), b)
}

// OpenRecord verifies a record signed by one of the trusted names keys and the claim inside it. The
// client's further checks (names.md §8) are the client's.
func OpenRecord(raw []byte, trusted []keys.AKey, now time.Time) (*Record, error) {
	e, err := objects.Verify(raw, now)
	if err != nil {
		return nil, err
	}
	if e.Label != objects.LabelNameRecord || !slices.ContainsFunc(trusted, e.Signer.Equal) {
		return nil, errBadObject
	}
	body := &objpb.NameRecord{}
	if err := proto.Unmarshal(e.Body, body); err != nil {
		return nil, errBadObject
	}
	c, err := OpenClaim(body.GetClaim())
	if err != nil {
		return nil, err
	}
	return &Record{Claim: c, Since: body.GetSince(), Checked: body.GetChecked()}, nil
}

// SealRemoval signs that the operator took name away at now.
func SealRemoval(key *keys.Signer, name string, now time.Time) ([]byte, error) {
	b, err := objects.Marshal(&objpb.NameRemoval{Name: name, Removed: uint64(now.Unix())})
	if err != nil {
		return nil, err
	}
	return objects.Seal(objects.LabelNameRemoval, key, uint64(now.Unix()), uint64(now.Add(quarantine).Unix()), b)
}

// OpenRemoval verifies a removal record signed by one of the trusted names keys.
func OpenRemoval(raw []byte, trusted []keys.AKey, now time.Time) (name string, removed uint64, err error) {
	e, err := objects.Verify(raw, now)
	if err != nil {
		return "", 0, err
	}
	if e.Label != objects.LabelNameRemoval || !slices.ContainsFunc(trusted, e.Signer.Equal) {
		return "", 0, errBadObject
	}
	body := &objpb.NameRemoval{}
	if err := proto.Unmarshal(e.Body, body); err != nil {
		return "", 0, errBadObject
	}
	return body.GetName(), body.GetRemoved(), nil
}

const puzzleLabel = "echofog/names1/puzzle"

// maxNonce bounds a puzzle solution.
const maxNonce = 32

// Solve finds a nonce for the puzzle. It is the client's work: about 2^bits hashes.
func Solve(challenge, request []byte, bits uint32) []byte {
	nonce := make([]byte, 8)
	for i := uint64(0); ; i++ {
		binary.BigEndian.PutUint64(nonce, i)
		if Solved(challenge, request, nonce, bits) {
			return nonce
		}
	}
}

// Solved reports SHA-256(label ‖ challenge ‖ SHA-256(request) ‖ nonce) starting with bits zeros.
func Solved(challenge, request, nonce []byte, bits uint32) bool {
	if len(nonce) == 0 || len(nonce) > maxNonce {
		return false
	}
	req := sha256.Sum256(request)
	h := sha256.New()
	h.Write([]byte(puzzleLabel))
	h.Write(challenge)
	h.Write(req[:])
	h.Write(nonce)
	sum := h.Sum(nil)
	return bits <= 64 && binary.BigEndian.Uint64(sum)>>(64-bits) == 0
}
