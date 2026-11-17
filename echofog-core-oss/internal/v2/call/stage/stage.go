// Package stage is the state of a stage in a voice room (docs/protocol/v2/stage.md, MSG-STAGE-1 part 1): the roster of
// speakers, its epoch, the hands, and the receiver's decision whether to play a peer. It is pure: no network, no clock of its
// own (the caller passes the time), bounded memory. The receiver is the judge; this package holds the rules.
package stage

import (
	"encoding/json"
	"time"
)

// The bounds of stage.md §3, §7.
const (
	MaxSpeakers   = 16
	MaxEpoch      = 1<<31 - 1
	MaxHands      = 32
	HandTTL       = 180 * time.Second
	MaxCounters   = 4096
	EntryHold     = 3 * time.Second
	ModeratorStep = 16
	ModeratorLate = 64
)

// Roster is the call's stage state: the epoch, the mode (0 open, 1 stage) and the speakers (call peers, base64url, 43 characters).
type Roster struct {
	N  uint32
	M  uint8
	Sp []string
}

// Hash is the first 8 bytes of SHA-256 of the canonical roster bytes, base64url (11 characters).
func (r Roster) Hash() string { return "" }

// EncodeStage is the `e` member of a `stage` message.
func EncodeStage(r Roster) json.RawMessage { return nil }

// ParseStage reads the `e` of a `stage` message: exact keys n, m, sp; at most 16 well-formed peers; no duplicates.
func ParseStage(e json.RawMessage) (Roster, bool) { return Roster{}, false }

// ParseGiveTake reads the `e` of a `give` or a `take`: exact keys p (a peer) and n.
func ParseGiveTake(e json.RawMessage) (peer string, n uint32, ok bool) { return "", 0, false }

// ParseHand reads the `e` of a `hand`: exact key u, 0 or 1.
func ParseHand(e json.RawMessage) (up, ok bool) { return false, false }

// WellFormedPeer says whether s is 43 characters of base64url that decode to 32 bytes.
func WellFormedPeer(s string) bool { return false }

// Role of an issuer of a roster.
type Role int

// The roles of a sender of a `stage`.
const (
	RoleNone Role = iota
	RoleModerator
	RoleStarter
)

// Sender is who sent a roster: its account (node ID in hex) and its role by the receiver's own copy of the log (a starter
// only when confirmed, U1).
type Sender struct {
	ID   string
	Role Role
}

// Context is what the receiver knows besides the roster.
type Context struct {
	// HostPeers are the call peers of the accounts that are hosts: they are speakers by §2 and must not be named in a roster.
	HostPeers []string
}

// Verdict of Apply.
type Verdict int

// The verdicts of Apply.
const (
	Dropped Verdict = iota
	Applied
	Replaced
)

// State is the stage of one call at one receiver.
type State struct{}

// New makes an empty state: open, epoch 0.
func New() *State { return &State{} }

// Held is the roster the state holds.
func (s *State) Held() Roster { return Roster{} }

// Apply judges a roster from a sender that the caller has checked is a host now and in the call.
func (s *State) Apply(from Sender, r Roster, c Context, now time.Time) Verdict { return Dropped }

// Closed forgets the roster and the mode (the stage was closed by the switch, or the call ended).
func (s *State) Reset() {}

// Enter marks the time this node entered the call.
func (s *State) Enter(now time.Time) {}

// NoteHost notes that an announcement of a host (a `stage`, or an `sm`) was received.
func (s *State) NoteHost() {}

// NoteSM notes the mode a host announced in `call`/`alive` (accepted only from a host).
func (s *State) NoteSM(m uint8) {}

// InStage says whether the receiver knows the call is in stage (a roster with m=1, or an sm=1 with no roster yet).
func (s *State) InStage() bool { return false }

// Allow is the receiver's decision whether to play the unit of a broadcaster: hostPeer is whether the broadcaster is a host's
// peer whose key the receiver holds; hostInCall whether a host is in the call.
func (s *State) Allow(peer string, hostPeer, hostInCall bool, now time.Time) bool { return true }

// Speaker says whether peer is named in the held roster.
func (s *State) Speaker(peer string) bool { return false }

// Hands are the raised hands at a host's node: at most 32, 180 s each.
type Hands struct{}

// NewHands makes an empty set.
func NewHands() *Hands { return &Hands{} }

// Raise puts a hand up; false if the set is full.
func (h *Hands) Raise(peer string, now time.Time) bool { return false }

// Lower takes a hand down.
func (h *Hands) Lower(peer string) {}

// Has says whether a hand of peer is up.
func (h *Hands) Has(peer string, now time.Time) bool { return false }

// Len is the number of hands up.
func (h *Hands) Len(now time.Time) int { return 0 }

// Order is the peers with a hand up, first raised first.
func (h *Hands) Order(now time.Time) []string { return nil }

// Limiter counts events of keys: at most burst per window, bounded to MaxCounters keys.
type Limiter struct{}

// NewLimiter makes an empty limiter.
func NewLimiter() *Limiter { return &Limiter{} }

// Allow counts one event of key and says whether it is within the rate.
func (l *Limiter) Allow(key string, burst int, window time.Duration, now time.Time) bool { return true }

// Size is the number of counters held.
func (l *Limiter) Size() int { return 0 }

// memory is the number of items the state holds (tests: the judge keeps no queue).
func (s *State) memory() int { return 0 }
