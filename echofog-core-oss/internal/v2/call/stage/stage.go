// Package stage is the state of a stage in a voice room (docs/protocol/v2/stage.md, MSG-STAGE-1 part 1): the roster of
// speakers, its epoch, the hands, and the receiver's decision whether to play a peer. It is pure: no network, no clock of its
// own (the caller passes the time), bounded memory. The receiver is the judge; this package holds the rules.
package stage

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"sort"
	"sync"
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
	// StageBurst and StageWindow are the rate of `stage` per sender: 5 per 10 s, for a new epoch only (M5).
	StageBurst  = 5
	StageWindow = 10 * time.Second
)

// Roster is the call's stage state: the epoch, the mode (0 open, 1 stage) and the speakers (call peers, base64url, 43 characters).
type Roster struct {
	N  uint32
	M  uint8
	Sp []string
}

func decodePeer(s string) ([]byte, bool) {
	if len(s) != 43 {
		return nil, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) != 32 {
		return nil, false
	}
	// the string must be the canonical encoding of the bytes (the unused bits of the last character are zero)
	if base64.RawURLEncoding.EncodeToString(b) != s {
		return nil, false
	}
	return b, true
}

// WellFormedPeer says whether s is 43 characters of base64url that decode to 32 bytes.
func WellFormedPeer(s string) bool { _, ok := decodePeer(s); return ok }

// canonical is the bytes the hash is taken over: the epoch (4 bytes, big endian), the mode (1 byte) and the speakers' 32-byte
// peers sorted by bytes.
func (r Roster) canonical() []byte {
	peers := make([][]byte, 0, len(r.Sp))
	for _, p := range r.Sp {
		if b, ok := decodePeer(p); ok {
			peers = append(peers, b)
		}
	}
	sort.Slice(peers, func(i, j int) bool { return bytes.Compare(peers[i], peers[j]) < 0 })
	out := make([]byte, 5, 5+32*len(peers))
	binary.BigEndian.PutUint32(out, r.N)
	out[4] = r.M
	for _, p := range peers {
		out = append(out, p...)
	}
	return out
}

// Hash is the first 8 bytes of SHA-256 of the canonical roster bytes, base64url (11 characters).
func (r Roster) Hash() string {
	h := sha256.Sum256(r.canonical())
	return base64.RawURLEncoding.EncodeToString(h[:8])
}

// EncodeStage is the `e` member of a `stage` message.
func EncodeStage(r Roster) json.RawMessage {
	sp := r.Sp
	if sp == nil {
		sp = []string{}
	}
	b, _ := json.Marshal(struct {
		N  uint32   `json:"n"`
		M  uint8    `json:"m"`
		Sp []string `json:"sp"`
	}{r.N, r.M, sp})
	return b
}

// EncodeGiveTake is the `e` member of a `give` or a `take`.
func EncodeGiveTake(peer string, n uint32) json.RawMessage {
	b, _ := json.Marshal(struct {
		P string `json:"p"`
		N uint32 `json:"n"`
	}{peer, n})
	return b
}

// members reads an object with exactly the given keys (Go reads keys without regard to case; here the spelling is exact).
func members(e json.RawMessage, keys ...string) (map[string]json.RawMessage, bool) {
	if len(e) == 0 || len(e) > 1024 {
		return nil, false
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(e, &m) != nil || len(m) != len(keys) {
		return nil, false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return nil, false
		}
	}
	return m, true
}

// number reads a JSON integer in 0..max without a fraction, an exponent or a sign.
func number(raw json.RawMessage, max uint64) (uint64, bool) {
	if len(raw) == 0 || len(raw) > 10 {
		return 0, false
	}
	var v uint64
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	if len(raw) > 1 && raw[0] == '0' || v > max {
		return 0, false
	}
	return v, true
}

// ParseStage reads the `e` of a `stage` message: exact keys n, m, sp; at most 16 well-formed peers; no duplicates.
func ParseStage(e json.RawMessage) (Roster, bool) {
	m, ok := members(e, "n", "m", "sp")
	if !ok {
		return Roster{}, false
	}
	n, ok1 := number(m["n"], MaxEpoch)
	mode, ok2 := number(m["m"], 1)
	if !ok1 || !ok2 || n == 0 {
		return Roster{}, false
	}
	var sp []string
	if json.Unmarshal(m["sp"], &sp) != nil || len(sp) > MaxSpeakers {
		return Roster{}, false
	}
	seen := make(map[string]struct{}, len(sp))
	for _, p := range sp {
		if !WellFormedPeer(p) {
			return Roster{}, false
		}
		if _, dup := seen[p]; dup {
			return Roster{}, false
		}
		seen[p] = struct{}{}
	}
	return Roster{N: uint32(n), M: uint8(mode), Sp: sp}, true
}

// ParseGiveTake reads the `e` of a `give` or a `take`: exact keys p (a peer) and n.
func ParseGiveTake(e json.RawMessage) (peer string, n uint32, ok bool) {
	m, ok := members(e, "p", "n")
	if !ok {
		return "", 0, false
	}
	var p string
	if json.Unmarshal(m["p"], &p) != nil || !WellFormedPeer(p) {
		return "", 0, false
	}
	v, ok := number(m["n"], MaxEpoch)
	if !ok {
		return "", 0, false
	}
	return p, uint32(v), true
}

// ParseHand reads the `e` of a `hand`: exact key u, 0 or 1.
func ParseHand(e json.RawMessage) (up, ok bool) {
	m, ok := members(e, "u")
	if !ok {
		return false, false
	}
	v, ok := number(m["u"], 1)
	return v == 1, ok
}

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

// better says whether issuer a has a higher precedence than b: the starter before every moderator; between moderators the
// smaller account ID first.
func better(a, b Sender) bool {
	if a.Role != b.Role {
		return a.Role > b.Role
	}
	return a.ID < b.ID
}

// State is the stage of one call at one receiver. It is safe for concurrent use.
type State struct {
	mu       sync.Mutex
	held     Roster
	issuer   Sender
	entered  time.Time
	hostSeen bool
	sm       int // -1 unknown, 0 open, 1 stage
	rate     *Limiter
}

// New makes an empty state: open, epoch 0.
func New() *State { return &State{sm: -1, rate: NewLimiter()} }

// Held is the roster the state holds.
func (s *State) Held() Roster {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.held
	r.Sp = append([]string(nil), r.Sp...)
	return r
}

// valid checks a roster against the bounds and the hosts' peers.
func valid(r Roster, c Context) bool {
	if r.N == 0 || r.N > MaxEpoch || r.M > 1 || len(r.Sp) > MaxSpeakers {
		return false
	}
	hosts := make(map[string]struct{}, len(c.HostPeers))
	for _, h := range c.HostPeers {
		hosts[h] = struct{}{}
	}
	seen := make(map[string]struct{}, len(r.Sp))
	for _, p := range r.Sp {
		if !WellFormedPeer(p) {
			return false
		}
		if _, dup := seen[p]; dup {
			return false
		}
		if _, host := hosts[p]; host {
			return false
		}
		seen[p] = struct{}{}
	}
	return true
}

// Apply judges a roster from a sender that the caller has checked is a host now and in the call.
func (s *State) Apply(from Sender, r Roster, c Context, now time.Time) Verdict {
	if from.Role != RoleStarter && from.Role != RoleModerator {
		return Dropped
	}
	if !valid(r, c) {
		return Dropped
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	held := s.held.N
	switch {
	case r.N < held:
		return Dropped // an older roster: no counter, no cost
	case r.N == held:
		// the same epoch: the issuer of the higher precedence wins, whatever the order of arrival
		if held == 0 || !better(from, s.issuer) {
			return Dropped
		}
		s.take(from, r)
		return Replaced
	}
	// a new epoch: counted per sender, and in range for a moderator (S-3)
	if !s.rate.Allow(from.ID, StageBurst, StageWindow, now) {
		return Dropped
	}
	if from.Role == RoleModerator {
		if held == 0 {
			if r.N > ModeratorLate {
				return Dropped
			}
		} else if r.N > held+ModeratorStep {
			return Dropped
		}
	}
	s.take(from, r)
	return Applied
}

func (s *State) take(from Sender, r Roster) {
	r.Sp = append([]string(nil), r.Sp...)
	s.held, s.issuer, s.hostSeen = r, from, true
}

// Reset forgets the roster, the mode and everything heard of the hosts (the stage was closed by the switch, or the call ended).
func (s *State) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held, s.issuer, s.hostSeen, s.sm, s.entered = Roster{}, Sender{}, false, -1, time.Time{} // no hold after a close: the node knows what the call is
}

// Enter marks the time this node entered the call.
func (s *State) Enter(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entered = now
}

// NoteHost notes that an announcement of a host (a `stage`, or an `sm`) was received.
func (s *State) NoteHost() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hostSeen = true
}

// NoteSM notes the mode a host announced in `call`/`alive` (the caller accepts it only from a host).
func (s *State) NoteSM(m uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m > 1 {
		return
	}
	if m == 0 && s.held.N == 0 && s.sm == 1 {
		return // "open" from a host that knows nothing yet does not open a node that waits for the roster of a stage; a roster closes it
	}
	s.sm = int(m)
	s.hostSeen = true
}

// inStage is InStage with the lock held.
func (s *State) inStage() bool {
	if s.held.N > 0 {
		return s.held.M == 1
	}
	return s.sm == 1
}

// InStage says whether the receiver knows the call is in stage (a roster with m=1, or an sm=1 with no roster yet).
func (s *State) InStage() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inStage()
}

// Waiting says whether the call is known to be in stage and no roster is held yet ("waiting for the stage").
func (s *State) Waiting() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held.N == 0 && s.sm == 1
}

// Everyone says whether Allow would let any peer through: the call is open and no hold is running. The judge asks it first, so that an
// open call costs one comparison per unit.
func (s *State) Everyone(now time.Time, hostInCall bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inStage() {
		return false
	}
	if s.held.N > 0 || s.sm == 0 || s.hostSeen || !hostInCall || s.entered.IsZero() {
		return true
	}
	return now.Sub(s.entered) >= EntryHold
}

// Allow is the receiver's decision whether to play the unit of a broadcaster: hostPeer is whether the broadcaster is a host's
// peer; hostInCall whether a host is in the call. A unit that is not allowed is dropped, never kept.
func (s *State) Allow(peer string, hostPeer, hostInCall bool, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inStage() {
		return hostPeer || s.speaker(peer)
	}
	if s.held.N > 0 {
		return true // a roster that says open
	}
	// nothing is held: a short hold at a late entry while a host is in the call, never without a host to wait for
	if s.sm == 0 || s.hostSeen || !hostInCall || s.entered.IsZero() {
		return true
	}
	if now.Sub(s.entered) < EntryHold {
		return hostPeer
	}
	return true
}

func (s *State) speaker(peer string) bool {
	for _, p := range s.held.Sp {
		if p == peer {
			return true
		}
	}
	return false
}

// Speaker says whether peer is named in the held roster.
func (s *State) Speaker(peer string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.speaker(peer)
}

// memory is the number of items the state holds (tests: the judge keeps no queue).
func (s *State) memory() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.held.Sp) + s.rate.Size()
}

// Hands are the raised hands at a host's node: at most 32, 180 s each.
type Hands struct {
	mu    sync.Mutex
	up    map[string]time.Time
	order []string
}

// NewHands makes an empty set.
func NewHands() *Hands { return &Hands{up: map[string]time.Time{}} }

func (h *Hands) expire(now time.Time) {
	keep := h.order[:0]
	for _, p := range h.order {
		if t, ok := h.up[p]; ok && now.Sub(t) < HandTTL && !now.Before(t) {
			keep = append(keep, p)
		} else {
			delete(h.up, p)
		}
	}
	h.order = keep
}

// Raise puts a hand up; false if the set is full. A hand that is up stays where it is in the queue.
func (h *Hands) Raise(peer string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	if _, ok := h.up[peer]; ok {
		return true
	}
	if len(h.order) >= MaxHands {
		return false
	}
	h.up[peer] = now
	h.order = append(h.order, peer)
	return true
}

// Lower takes a hand down.
func (h *Hands) Lower(peer string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.up[peer]; !ok {
		return
	}
	delete(h.up, peer)
	for i, p := range h.order {
		if p == peer {
			h.order = append(h.order[:i], h.order[i+1:]...)
			break
		}
	}
}

// Clear takes every hand down.
func (h *Hands) Clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.up, h.order = map[string]time.Time{}, nil
}

// Has says whether a hand of peer is up.
func (h *Hands) Has(peer string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	_, ok := h.up[peer]
	return ok
}

// Len is the number of hands up.
func (h *Hands) Len(now time.Time) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	return len(h.order)
}

// Order is the peers with a hand up, first raised first.
func (h *Hands) Order(now time.Time) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	return append([]string(nil), h.order...)
}

// Limiter counts events of keys: at most burst per window, bounded to MaxCounters keys. It is safe for concurrent use.
type Limiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

// NewLimiter makes an empty limiter.
func NewLimiter() *Limiter { return &Limiter{m: map[string][]time.Time{}} }

func counted(ts []time.Time, window time.Duration, now time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if !now.Before(t) && now.Sub(t) < window {
			out = append(out, t)
		}
	}
	return out
}

// Allow counts one event of key and says whether it is within the rate. A key whose counter cannot be made (every counter is
// alive and the bound is reached) is refused: the event that needs a new counter is dropped.
func (l *Limiter) Allow(key string, burst int, window time.Duration, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	ts, known := l.m[key]
	ts = counted(ts, window, now)
	if len(ts) >= burst {
		l.m[key] = ts
		return false
	}
	if !known && len(l.m) >= MaxCounters {
		for k, v := range l.m {
			if len(counted(v, window, now)) == 0 {
				delete(l.m, k)
			}
		}
		if len(l.m) >= MaxCounters {
			return false
		}
	}
	l.m[key] = append(ts, now)
	return true
}

// Size is the number of counters held.
func (l *Limiter) Size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}
