// Package dice is the fair dice and coin of a call (MSG-DICE-1, docs/protocol/v2/dice.md): the
// commitment, the manifest, the result and the number rolled, the strict reading of the four phases of the
// wire, and, in engine.go, the receiver's state machine of a roll.
//
// A roll is a hash of the secrets of all participants, each fixed by a commitment before any is shown, so
// nobody - the thrower included - chooses the result. The package does no I/O and holds no clock of its
// own: the engine takes the time and the host as arguments, so every rule of the specification is a test.
package dice

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// ID is a node ID: the authenticated account of a participant.
type ID [32]byte

// RollID is the 16 random bytes the opener chooses for a roll.
type RollID [16]byte

// Prefix is the first 16 bytes of a node ID, how `close` names a participant.
type Prefix [16]byte

// Prefix returns the first 16 bytes of the ID.
func (id ID) Prefix() (p Prefix) { copy(p[:], id[:16]); return }

// Phase is one of the four phases of a roll on the wire.
type Phase string

// The phases of dice.md section 1.
const (
	PhaseOpen   Phase = "open"
	PhaseCommit Phase = "commit"
	PhaseClose  Phase = "close"
	PhaseReveal Phase = "reveal"
)

// Limits of the specification.
const (
	MaxParticipants = 16 // dice.md section 2
	MaxCallMembers  = 32 // members of the call for a node to open a roll
	MinParticipants = 2
)

// Sides are the dice and the coin of dice.md section 1.
var Sides = []int{2, 4, 6, 8, 10, 12, 20}

// ValidSides reports whether n is one of the seven.
func ValidSides(n int) bool { return slices.Contains(Sides, n) }

// Ctx names the call a roll belongs to: the group, the room and the call id of the event. They are bound into the
// commitment and the manifest (dice.md section 3), so a roll of one call is no use in another.
type Ctx struct{ G, R, C string }

func str(b []byte, s string) []byte {
	b = binary.BigEndian.AppendUint16(b, uint16(len(s)))
	return append(b, s...)
}

func (c Ctx) bytes(b []byte) []byte {
	b = str(b, c.G)
	b = str(b, c.R)
	return str(b, c.C)
}

// Commit is the commitment of participant id with secret s to the roll (opener, i, n) of ctx (section 3.1).
func Commit(ctx Ctx, opener ID, i RollID, n int, id ID, s [32]byte) [32]byte {
	b := []byte("echofog/dice/commit/2")
	b = ctx.bytes(b)
	b = append(b, opener[:]...)
	b = append(b, i[:]...)
	b = append(b, byte(n))
	b = append(b, id[:]...)
	b = append(b, s[:]...)
	return sha256.Sum256(b)
}

// Member is one participant of a roll with the commitment it made.
type Member struct {
	ID ID
	H  [32]byte
}

// SortMembers puts the participants in the order of section 3.2: ascending by node ID.
func SortMembers(ms []Member) {
	slices.SortFunc(ms, func(a, b Member) int { return slices.Compare(a.ID[:], b.ID[:]) })
}

// Manifest is the fingerprint of who is in the roll and what each promised (section 3.2). ms must be sorted
// (SortMembers); it is not changed.
func Manifest(ctx Ctx, opener ID, i RollID, n int, ms []Member) [32]byte {
	b := []byte("echofog/dice/manifest/2")
	b = ctx.bytes(b)
	b = append(b, opener[:]...)
	b = append(b, i[:]...)
	b = append(b, byte(n), byte(len(ms)))
	for _, m := range ms {
		b = append(b, m.ID[:]...)
		b = append(b, m.H[:]...)
	}
	return sha256.Sum256(b)
}

// Seed is R of section 3.3: the manifest and the secrets in the order of the manifest.
func Seed(manifest [32]byte, secrets [][32]byte) [32]byte {
	b := []byte("echofog/dice/result/2")
	b = append(b, manifest[:]...)
	for _, s := range secrets {
		b = append(b, s[:]...)
	}
	return sha256.Sum256(b)
}

// Uniform returns an unbiased number in [0, n) from the seed (section 3.3), by rejection: the loop is
// deterministic, so every node that holds the same seed gets the same number. n must be at least 1.
func Uniform(seed [32]byte, n uint64) uint64 {
	return UniformFrom(n, func(ctr uint32) uint64 {
		b := []byte("echofog/dice/value/2")
		b = append(b, seed[:]...)
		b = binary.BigEndian.AppendUint32(b, ctr)
		h := sha256.Sum256(b)
		return binary.BigEndian.Uint64(h[:8])
	})
}

// UniformFrom is the rejection loop of Uniform over any source of 64-bit draws, one per counter: a draw in the
// last, partial block of 2^64 is rejected and the next counter is tried. It exists so that the retry, which a
// hash reaches with chance below 2^-58, has a test and a vector.
func UniformFrom(n uint64, draw func(ctr uint32) uint64) uint64 {
	rem := ((^uint64(0) % n) + 1) % n // 2^64 mod n
	all := rem == 0                   // n divides 2^64: every draw is fair
	lim := ^uint64(0) - rem + 1       // 2^64 - rem, when rem > 0
	for ctr := uint32(0); ; ctr++ {
		x := draw(ctr)
		if all || x < lim {
			return x % n
		}
	}
}

// Value is what a die with n sides shows: 1..n. A coin is n = 2: 1 is heads (орёл), 2 is tails (решка).
func Value(seed [32]byte, n int) int { return 1 + int(Uniform(seed, uint64(n))) }

// Expand is the public number a later feature draws from the seed (section 3.3): label names the use, k the
// index of the draw. It is public: every bystander computes it, so it MUST NOT deal anything secret.
func Expand(seed [32]byte, label string, k uint32) [32]byte {
	b := []byte("echofog/dice/expand/2")
	b = append(b, seed[:]...)
	b = append(b, byte(len(label)))
	b = append(b, label...)
	b = binary.BigEndian.AppendUint32(b, k)
	return sha256.Sum256(b)
}

// ---- the wire -----------------------------------------------------------------------------------------------

// Event is one phase of a roll, as the member "e" of a call announcement carries it (section 1). Only the
// members of its phase are set.
type Event struct {
	Ph Phase
	I  RollID
	N  int      // open
	O  ID       // commit, reveal: the opener
	H  [32]byte // commit
	P  []Prefix // close
	S  [32]byte // reveal
	M  [32]byte // reveal: the manifest the revealer computed
	NM bool     // reveal: M is empty (the revealer could not build the manifest, section 7.4)
}

// ErrWire reports a payload that is dropped whole.
var ErrWire = errors.New("dice: payload refused")

// maxE bounds the member "e" before it is parsed: the largest is a close with 16 participants.
const maxE = 900

func hexExact(raw json.RawMessage, n int) ([]byte, bool) {
	var s string
	if json.Unmarshal(raw, &s) != nil || len(s) != 2*n {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return nil, false // lower case only
		}
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

// Decode reads the member "e" of a call announcement. It is strict: a member of another type, length or case,
// a phase it does not know, or a member that its phase needs and lacks drops the event; a member the phase does
// not have is ignored. A key is read exactly as written (an upper-case key is not a known member).
func Decode(raw json.RawMessage) (Event, error) {
	var ev Event
	if len(raw) == 0 || len(raw) > maxE {
		return ev, ErrWire
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return ev, ErrWire
	}
	var ph string
	if r, ok := m["ph"]; !ok || json.Unmarshal(r, &ph) != nil {
		return ev, ErrWire
	}
	ev.Ph = Phase(ph)
	get := func(key string, n int) ([]byte, bool) {
		r, ok := m[key]
		if !ok {
			return nil, false
		}
		return hexExact(r, n)
	}
	i, ok := get("i", 16)
	if !ok {
		return ev, ErrWire
	}
	copy(ev.I[:], i)
	switch ev.Ph {
	case PhaseOpen:
		var n int
		r, ok := m["n"]
		if !ok || json.Unmarshal(r, &n) != nil || !ValidSides(n) {
			return ev, ErrWire
		}
		ev.N = n
	case PhaseCommit:
		o, ok1 := get("o", 32)
		h, ok2 := get("h", 32)
		if !ok1 || !ok2 {
			return ev, ErrWire
		}
		copy(ev.O[:], o)
		copy(ev.H[:], h)
	case PhaseClose:
		r, ok := m["p"]
		var ps []json.RawMessage
		if !ok || json.Unmarshal(r, &ps) != nil || len(ps) < MinParticipants || len(ps) > MaxParticipants {
			return ev, ErrWire
		}
		for _, pr := range ps {
			b, ok := hexExact(pr, 16)
			if !ok {
				return ev, ErrWire
			}
			var p Prefix
			copy(p[:], b)
			if n := len(ev.P); n > 0 && slices.Compare(ev.P[n-1][:], p[:]) >= 0 {
				return ev, ErrWire // strictly ascending, so also distinct
			}
			ev.P = append(ev.P, p)
		}
	case PhaseReveal:
		o, ok1 := get("o", 32)
		s, ok2 := get("s", 32)
		if !ok1 || !ok2 {
			return ev, ErrWire
		}
		copy(ev.O[:], o)
		copy(ev.S[:], s)
		mr, ok := m["m"]
		if !ok {
			return ev, ErrWire
		}
		if string(mr) == `""` {
			ev.NM = true
		} else if b, ok := hexExact(mr, 32); ok {
			copy(ev.M[:], b)
		} else {
			return ev, ErrWire
		}
	default:
		return ev, ErrWire
	}
	return ev, nil
}

// JSON writes the member "e" of an event.
func (ev Event) JSON() json.RawMessage {
	h := func(b []byte) string { return hex.EncodeToString(b) }
	var s string
	switch ev.Ph {
	case PhaseOpen:
		s = fmt.Sprintf(`{"ph":"open","i":"%s","n":%d}`, h(ev.I[:]), ev.N)
	case PhaseCommit:
		s = fmt.Sprintf(`{"ph":"commit","o":"%s","i":"%s","h":"%s"}`, h(ev.O[:]), h(ev.I[:]), h(ev.H[:]))
	case PhaseClose:
		ps := make([]string, len(ev.P))
		for k, p := range ev.P {
			ps[k] = `"` + h(p[:]) + `"`
		}
		list := ""
		for k, p := range ps {
			if k > 0 {
				list += ","
			}
			list += p
		}
		s = fmt.Sprintf(`{"ph":"close","i":"%s","p":[%s]}`, h(ev.I[:]), list)
	case PhaseReveal:
		m := `""`
		if !ev.NM {
			m = `"` + h(ev.M[:]) + `"`
		}
		s = fmt.Sprintf(`{"ph":"reveal","o":"%s","i":"%s","s":"%s","m":%s}`, h(ev.O[:]), h(ev.I[:]), h(ev.S[:]), m)
	}
	return json.RawMessage(s)
}
