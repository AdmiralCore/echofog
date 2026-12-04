// Package door is the door of a voice room (MSG-KNOCK-1b, docs/protocol/v2/services.md §9.4): the bound
// call id, the ticket, the coordinator's challenges and seats, the receiver's queue of knocks, the door
// manifest, the election of a coordinator that keeps the door, and the strict reader of the door's
// announcements. It knows no group and no network: the layer above gives it a view of the group log.
package door

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

type (
	Node = [32]byte // an account: SHA-256(0x01 ‖ public key)
	Peer = [32]byte // a device: SHA-256(akey)
)

// MaxSeats is how many seats a closed room holds: the manifest lists them all.
const MaxSeats = 64

// IDPrefix begins the id of every call with a door.
const IDPrefix = "d1."

const (
	ticketDomain    = "echofog/call2/door-ticket"
	manifestDomain  = "echofog/call2/door-manifest"
	challengeDomain = "echofog/call2/door-challenge"
	idDomain        = "echofog/call2/door-id"

	ticketMagic   = "EFDT"
	manifestMagic = "EFDM"
	ticketVer     = 1

	maxTicket    = 400
	maxName      = 64
	maxCallIDLen = 67
	maxMetadata  = 1024
	maxTK        = 540
	maxManifestN = 64
	prefix       = "fogcall2:"

	ChallengeLife = 30 * time.Second
	AskEvery      = 5 * time.Second
	JoinEvery     = 2 * time.Second
	RefusalWindow = 60 * time.Second
	RefusalLimit  = 8
	IgnoreFor     = 60 * time.Second
	ReturnGrace   = 60 * time.Second
	maxChallenges = 64
	perAccount    = 2
	maxSeats      = MaxSeats
	maxSeenMsgs   = 1024
)

// Group is the coordinator's view of the group log. A coordinator without a copy of it has HasLog false.
type Group interface {
	HasLog() bool
	Member(Node) bool    // a member of the group that may speak in the room
	Moderator(Node) bool // holds the right Manage
}

// Config makes a Door.
type Config struct {
	CallID, Group, Room string
	Starter             Node
	Salt                [16]byte
	Log                 Group
	Now                 func() time.Time
	Rand                io.Reader
}

func lp8(s string) []byte { return append([]byte{byte(len(s))}, s...) }

// CallID is the bound id of a call with a door; "" when a name is longer than 64 bytes.
func CallID(starter Node, group, room string, salt [16]byte) string {
	if len(group) > maxName || len(room) > maxName {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(idDomain))
	h.Write(starter[:])
	h.Write(lp8(group))
	h.Write(lp8(room))
	h.Write(salt[:])
	return IDPrefix + hex.EncodeToString(h.Sum(nil))
}

// ValidID says whether id has the form of a door id: "d1." and 64 lower-case hex characters.
func ValidID(id string) bool {
	if len(id) != maxCallIDLen || !strings.HasPrefix(id, IDPrefix) {
		return false
	}
	return isHex(id[len(IDPrefix):], 64)
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------------------------
// Ticket

// Ticket is the signed permission to enter.
type Ticket struct {
	Ver                 byte
	CallID, Group, Room string
	Peer                Peer
	Node                Node
	OpenerKey           [33]byte
	Challenge           [16]byte
}

func (t Ticket) body() []byte {
	var b bytes.Buffer
	b.WriteString(ticketMagic)
	b.WriteByte(t.Ver)
	b.Write(lp8(t.CallID))
	b.Write(lp8(t.Group))
	b.Write(lp8(t.Room))
	b.Write(t.Peer[:])
	b.Write(t.Node[:])
	b.Write(t.OpenerKey[:])
	b.Write(t.Challenge[:])
	return b.Bytes()
}

// Sign returns the ticket's bytes, signed by the opener's account key.
func (t Ticket) Sign(priv ed25519.PrivateKey) []byte {
	if len(t.CallID) > maxCallIDLen || len(t.Group) > maxName || len(t.Room) > maxName {
		return nil
	}
	body := t.body()
	sig := ed25519.Sign(priv, append([]byte(ticketDomain), body...))
	return append(body, sig...)
}

// SignWith is Sign for a signer that holds its key elsewhere (the account's, in the app): sign gets
// the domain-separated bytes. nil when a name is too long or the signer fails.
func (t Ticket) SignWith(sign func([]byte) ([]byte, error)) []byte {
	if len(t.CallID) > maxCallIDLen || len(t.Group) > maxName || len(t.Room) > maxName || sign == nil {
		return nil
	}
	body := t.body()
	sig, err := sign(append([]byte(ticketDomain), body...))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil
	}
	return append(body, sig...)
}

// ReadTicket reads a ticket's fields without judging it: a knocker uses it to see whether an admit names
// its own peer, node and challenge before it sends the ticket on.
func ReadTicket(raw []byte) (Ticket, bool) {
	t, why := parseTicket(raw)
	return t.Ticket, why == ""
}

// parsedTicket is a ticket read from bytes, with the part the signature covers.
type parsedTicket struct {
	Ticket
	body, sig []byte
}

// parseTicket reads a ticket; the reason is the vector's.
func parseTicket(raw []byte) (parsedTicket, string) {
	var t parsedTicket
	if len(raw) > maxTicket {
		return t, "length"
	}
	p := raw
	take := func(n int) []byte {
		if len(p) < n {
			return nil
		}
		b := p[:n]
		p = p[n:]
		return b
	}
	takeLP := func(limit int) (string, bool) {
		l := take(1)
		if l == nil || int(l[0]) > limit {
			return "", false
		}
		if l[0] == 0 {
			return "", true
		}
		b := take(int(l[0]))
		return string(b), b != nil
	}
	if !bytes.Equal(take(4), []byte(ticketMagic)) {
		return t, "magic"
	}
	v := take(1)
	if v == nil || v[0] != ticketVer {
		return t, "version"
	}
	t.Ver = v[0]
	var ok1, ok2, ok3 bool
	t.CallID, ok1 = takeLP(maxCallIDLen)
	t.Group, ok2 = takeLP(maxName)
	t.Room, ok3 = takeLP(maxName)
	if !ok1 || !ok2 || !ok3 {
		return t, "malformed"
	}
	peer, node, akey, ch := take(32), take(32), take(33), take(16)
	if peer == nil || node == nil || akey == nil || ch == nil {
		return t, "malformed"
	}
	t.body = raw[:len(raw)-len(p)]
	if len(p) != 64 {
		return t, "malformed"
	}
	t.sig = p
	copy(t.Peer[:], peer)
	copy(t.Node[:], node)
	copy(t.OpenerKey[:], akey)
	copy(t.Challenge[:], ch)
	return t, ""
}

// ---------------------------------------------------------------------------------------------
// The coordinator

type challenge struct {
	ch   [16]byte
	node Node
	at   time.Time
}

type seat struct {
	node Node
	fp   [8]byte // SKFingerprint of the per-call media signing key
}

// SKFingerprint is the 8-byte fingerprint of a member's per-call signing key that a manifest carries.
func SKFingerprint(sk []byte) (fp [8]byte) {
	h := sha256.Sum256(sk)
	copy(fp[:], h[:8])
	return
}

type graced struct {
	seat
	until time.Time
}

// Door is the coordinator's side of a call with a door.
type Door struct {
	mu   sync.Mutex
	cfg  Config
	now  func() time.Time
	rnd  io.Reader
	chs  map[Peer]*challenge
	seat map[Peer]*seat
	gr   map[Peer]graced
	gone map[Peer]time.Time // peers that left, were kicked or lost the group, for the manifest's removed journal

	lastAsk  map[Peer]time.Time
	lastJoin map[Peer]time.Time
	refused  map[Peer][]time.Time
	ignore   map[Peer]time.Time
	seen     map[string]struct{}
	seenQ    []string
}

// New makes the door of one call.
func New(cfg Config) *Door {
	d := &Door{cfg: cfg, now: cfg.Now, rnd: cfg.Rand, chs: map[Peer]*challenge{}, seat: map[Peer]*seat{}, gr: map[Peer]graced{}, gone: map[Peer]time.Time{},
		lastAsk: map[Peer]time.Time{}, lastJoin: map[Peer]time.Time{}, refused: map[Peer][]time.Time{},
		ignore: map[Peer]time.Time{}, seen: map[string]struct{}{}}
	if d.now == nil {
		d.now = time.Now
	}
	if d.rnd == nil {
		d.rnd = rand.Reader
	}
	return d
}

func (d *Door) hasLog() bool { return d.cfg.Log != nil && d.cfg.Log.HasLog() }

// pruneChallenges forgets challenges older than their life. Only Ask calls it: a join that presents an
// expired challenge must still find it (and take it), so that the refusal is "expired". Call with mu held.
func (d *Door) pruneChallenges(now time.Time) {
	for p, c := range d.chs {
		if now.Sub(c.at) > ChallengeLife {
			delete(d.chs, p)
		}
	}
}

// pruneGrace forgets graces that ended. Call with mu held.
func (d *Door) pruneGrace(now time.Time) {
	for p, g := range d.gr {
		if !now.Before(g.until) {
			delete(d.gr, p)
		}
	}
}

func (d *Door) countOf(n Node) int {
	k := 0
	for _, c := range d.chs {
		if c.node == n {
			k++
		}
	}
	return k
}

// evict drops the oldest challenge that satisfies pick. Call with mu held.
func (d *Door) evict(pick func(Peer, *challenge) bool) {
	var op Peer
	var oc *challenge
	for p, c := range d.chs {
		if !pick(p, c) {
			continue
		}
		if oc == nil || c.at.Before(oc.at) {
			op, oc = p, c
		}
	}
	if oc != nil {
		delete(d.chs, op)
	}
}

// Ask issues a challenge to a device; ok is false when the coordinator stays silent. The caller has
// already checked that the origin of the signal is peer.
func (d *Door) Ask(peer Peer, node Node) (ch [16]byte, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.pruneChallenges(now)
	d.pruneGrace(now)
	if d.hasLog() && !d.cfg.Log.Member(node) {
		return ch, false
	}
	if t, seen := d.lastAsk[peer]; seen && now.Sub(t) < AskEvery && !now.Before(t) {
		return ch, false
	}
	if len(d.lastAsk) >= 4096 {
		d.lastAsk = map[Peer]time.Time{}
	}
	d.lastAsk[peer] = now
	delete(d.chs, peer) // one challenge per device: a new ask replaces it
	if d.countOf(node) >= perAccount {
		d.evict(func(_ Peer, c *challenge) bool { return c.node == node })
	}
	if len(d.chs) >= maxChallenges {
		per := map[Node]int{}
		most := 0
		for _, c := range d.chs {
			per[c.node]++
			if per[c.node] > most {
				most = per[c.node]
			}
		}
		d.evict(func(_ Peer, c *challenge) bool { return per[c.node] == most })
	}
	if _, err := io.ReadFull(d.rnd, ch[:]); err != nil {
		return [16]byte{}, false
	}
	d.chs[peer] = &challenge{ch: ch, node: node, at: now}
	return ch, true
}

func (d *Door) refuse(peer Peer, now time.Time, why string) (bool, string) {
	l := d.refused[peer]
	cut := 0
	for cut < len(l) && now.Sub(l[cut]) > RefusalWindow {
		cut++
	}
	l = append(l[cut:], now)
	if len(d.refused) >= 4096 {
		d.refused = map[Peer][]time.Time{}
	}
	d.refused[peer] = l
	if len(l) >= RefusalLimit {
		d.ignore[peer] = now.Add(IgnoreFor)
		delete(d.refused, peer)
	}
	return false, why
}

// Join verifies a ticket and seats the peer. why names the first failed step (tests only; on the wire a
// refusal is silence). sk is the per-call media signing key of the joiner; msgID names a relayed message.
func (d *Door) Join(peer Peer, node Node, ticket, sk []byte, msgID string) (ok bool, why string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.pruneGrace(now)
	if msgID != "" {
		if _, dup := d.seen[msgID]; dup {
			return false, "repeat" // a relayed repeat counts for no limit
		}
		if len(d.seenQ) >= maxSeenMsgs {
			delete(d.seen, d.seenQ[0])
			d.seenQ = d.seenQ[1:]
		}
		d.seen[msgID] = struct{}{}
		d.seenQ = append(d.seenQ, msgID)
	}
	if until, ign := d.ignore[peer]; ign {
		if now.Before(until) {
			return false, "ignored"
		}
		delete(d.ignore, peer)
	}
	// a seated peer: the same key is an idempotent join; another is refused and the seat stays
	if s, in := d.seat[peer]; in {
		if s.node == node && s.fp == SKFingerprint(sk) {
			return true, ""
		}
		return false, "key"
	}
	// a return after silence, inside the grace and with the same key: no ticket
	if g, in := d.gr[peer]; in && now.Before(g.until) && g.node == node && (g.fp == SKFingerprint(sk) || g.fp == [8]byte{}) && len(ticket) == 0 {
		delete(d.gr, peer)
		d.seat[peer] = &seat{node: node, fp: SKFingerprint(sk)}
		return true, ""
	}
	if t, seen := d.lastJoin[peer]; seen && now.Sub(t) < JoinEvery && !now.Before(t) {
		return false, "rate"
	}
	if len(d.lastJoin) >= 4096 {
		d.lastJoin = map[Peer]time.Time{}
	}
	d.lastJoin[peer] = now
	if why := d.verify(peer, node, ticket, now); why != "" {
		return d.refuse(peer, now, why)
	}
	if len(d.seat) >= maxSeats {
		// the 65th person is refused like any other refusal, and the join took its challenge (one-shot)
		return d.refuse(peer, now, "full")
	}
	d.seat[peer] = &seat{node: node, fp: SKFingerprint(sk)}
	delete(d.gr, peer)
	delete(d.gone, peer)
	return true, ""
}

// verify runs the steps of §9.4.5 in order. The challenge is taken at step 4 whether or not the rest holds.
// Call with mu held.
func (d *Door) verify(peer Peer, node Node, raw []byte, now time.Time) string {
	t, why := parseTicket(raw)
	if why != "" {
		return why
	}
	if t.CallID != d.cfg.CallID || t.Group != d.cfg.Group || t.Room != d.cfg.Room {
		return "other call"
	}
	if t.Peer != peer || t.Node != node {
		return "other knocker"
	}
	c, has := d.chs[peer]
	if !has || c.ch != t.Challenge {
		return "no such challenge"
	}
	delete(d.chs, peer)
	if now.Sub(c.at) > ChallengeLife {
		return "expired"
	}
	log := d.hasLog()
	if log && !d.cfg.Log.Member(node) {
		return "knocker is not a member"
	}
	opener := sha256.Sum256(t.OpenerKey[:])
	signer := opener == d.cfg.Starter && (!log || d.cfg.Log.Member(opener))
	if log && d.cfg.Log.Moderator(opener) {
		signer = true
	}
	if !signer {
		return "signer"
	}
	if t.OpenerKey[0] != 1 || !ed25519.Verify(ed25519.PublicKey(t.OpenerKey[1:]), append([]byte(ticketDomain), t.body...), t.sig) {
		return "signature"
	}
	return ""
}

// Seated says whether the peer is inside.
func (d *Door) Seated(p Peer) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.seat[p]
	return ok
}

// SeatNodes lists the accounts that hold a seat, without repeats.
func (d *Door) SeatNodes() []Node {
	d.mu.Lock()
	defer d.mu.Unlock()
	seen := map[Node]bool{}
	var out []Node
	for _, s := range d.seat {
		if !seen[s.node] {
			seen[s.node] = true
			out = append(out, s.node)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out
}

// Seats lists the peers inside, in order.
func (d *Door) Seats() []Peer {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Peer, 0, len(d.seat))
	for p := range d.seat {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out
}

// Leave removes the seat at once (an explicit leave, a kick, the end), and its grace and challenge.
func (d *Door) Leave(p Peer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, was := d.seat[p]
	_, wasGr := d.gr[p]
	delete(d.seat, p)
	delete(d.gr, p)
	delete(d.chs, p)
	if was || wasGr {
		d.noteGone(p)
	}
}

func (d *Door) noteGone(p Peer) {
	if len(d.gone) >= maxManifestN {
		var op Peer
		var ot time.Time
		first := true
		for k, t := range d.gone {
			if first || t.Before(ot) {
				op, ot, first = k, t, false
			}
		}
		delete(d.gone, op)
	}
	d.gone[p] = d.now()
}

// Silent says the peer stopped answering: its seat becomes a return grace of 60 s.
func (d *Door) Silent(p Peer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s, ok := d.seat[p]; ok {
		delete(d.seat, p)
		if len(d.gr) < maxSeats {
			d.gr[p] = graced{seat: *s, until: d.now().Add(ReturnGrace)}
		}
	}
}

// NodeLeftGroup removes every seat, grace and challenge of an account that is no longer in the group
// and returns the peers whose seat went.
func (d *Door) NodeLeftGroup(n Node) []Peer {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []Peer
	for p, s := range d.seat {
		if s.node == n {
			out = append(out, p)
			delete(d.seat, p)
			d.noteGone(p)
		}
	}
	for p, g := range d.gr {
		if g.node == n {
			delete(d.gr, p)
		}
	}
	for p, c := range d.chs {
		if c.node == n {
			delete(d.chs, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out
}

// ---------------------------------------------------------------------------------------------
// The opener's queue of knocks

// Offer is a challenge a knocker holds and the device that issued it. A knock carries up to four of them,
// because the knocker asks several candidates for the coordinator and does not know which one is it.
type Offer struct {
	Issuer Peer
	Ch     [16]byte
}

// MaxOffers is how many challenges one knock carries.
const MaxOffers = 4

// EncodeOffers writes the `ch` member of a knock: one challenge with no issuer is its 32 hex characters (the
// first form); otherwise each offer is issuer(32) ‖ challenge(16) in hex.
func EncodeOffers(o []Offer) string {
	if len(o) == 1 && o[0].Issuer == (Peer{}) {
		return hex.EncodeToString(o[0].Ch[:])
	}
	var b []byte
	for _, x := range o {
		b = append(b, x.Issuer[:]...)
		b = append(b, x.Ch[:]...)
	}
	return hex.EncodeToString(b)
}

// ParseOffers reads the `ch` member of a knock: 32 hex characters, or 96 per offer with at most four.
func ParseOffers(s string) ([]Offer, bool) {
	if isHex(s, 32) {
		raw, _ := hex.DecodeString(s)
		var o Offer
		copy(o.Ch[:], raw)
		return []Offer{o}, true
	}
	if len(s) == 0 || len(s)%96 != 0 || len(s)/96 > MaxOffers {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return nil, false
		}
	}
	raw, _ := hex.DecodeString(s)
	var out []Offer
	for i := 0; i+48 <= len(raw); i += 48 {
		var o Offer
		copy(o.Issuer[:], raw[i:i+32])
		copy(o.Ch[:], raw[i+32:i+48])
		out = append(out, o)
	}
	return out, true
}

// Knock is a waiting knock.
type Knock struct {
	From   Node
	Peer   Peer
	Ch     [16]byte // the first challenge, for a knock that names none of its issuers
	Offers []Offer
	At     time.Time
}

// NodeLimiter counts the knock messages a node accepts across all its rooms: 8 in a second.
type NodeLimiter struct {
	mu  sync.Mutex
	now func() time.Time
	at  []time.Time
}

func NewNodeLimiter(now func() time.Time) *NodeLimiter { return &NodeLimiter{now: now} }

func (l *NodeLimiter) allow() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.now()
	i := 0
	for i < len(l.at) && t.Sub(l.at[i]) >= time.Second {
		i++
	}
	l.at = l.at[i:]
	if len(l.at) >= 8 {
		return false
	}
	l.at = append(l.at, t)
	return true
}

const (
	knockEvery = 20 * time.Second
	knockTTL   = 30 * time.Second
	knockQueue = 16
	knockKeep  = 256
)

// Knocks is the queue of knocks one opener holds for one call.
type Knocks struct {
	mu   sync.Mutex
	now  func() time.Time
	lim  *NodeLimiter
	wait map[Node]Knock
	last map[Node]time.Time
}

func NewKnocks(now func() time.Time, lim *NodeLimiter) *Knocks {
	if lim == nil {
		lim = NewNodeLimiter(now)
	}
	return &Knocks{now: now, lim: lim, wait: map[Node]Knock{}, last: map[Node]time.Time{}}
}

func (k *Knocks) prune(t time.Time) {
	for n, w := range k.wait {
		if t.Sub(w.At) > knockTTL {
			delete(k.wait, n)
		}
	}
	for n, at := range k.last {
		if t.Sub(at) >= knockEvery {
			delete(k.last, n)
		}
	}
}

// Accept queues a knock; false (silence) when any limit holds.
func (k *Knocks) Accept(from Node, kp Peer, ch [16]byte) bool {
	return k.AcceptOffers(from, kp, []Offer{{Ch: ch}})
}

// AcceptOffers queues a knock that carries its challenges; false (silence) when any limit holds.
func (k *Knocks) AcceptOffers(from Node, kp Peer, offers []Offer) bool {
	if len(offers) == 0 || len(offers) > MaxOffers {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	t := k.now()
	k.prune(t)
	if _, w := k.wait[from]; w {
		return false
	}
	if at, ok := k.last[from]; ok && t.Sub(at) < knockEvery {
		return false
	}
	if len(k.wait) >= knockQueue || len(k.last) >= knockKeep {
		return false
	}
	if !k.lim.allow() {
		return false
	}
	k.wait[from] = Knock{From: from, Peer: kp, Ch: offers[0].Ch, Offers: append([]Offer(nil), offers...), At: t}
	k.last[from] = t
	return true
}

// Cancel drops a waiting knock; it creates nothing when there is none.
func (k *Knocks) Cancel(from Node) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.wait, from)
}

// Waiting lists the knocks, oldest first.
func (k *Knocks) Waiting() []Knock {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.prune(k.now())
	out := make([]Knock, 0, len(k.wait))
	for _, w := range k.wait {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Take removes and returns a knock that is being answered.
func (k *Knocks) Take(from Node) (Knock, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.prune(k.now())
	w, ok := k.wait[from]
	delete(k.wait, from)
	return w, ok
}

// ---------------------------------------------------------------------------------------------
// The manifest

// Entry is one line of a manifest list: a seat (Extra is the 8-byte fingerprint of its key), a removed
// peer (2 bytes: seconds since) or a grace entry (1 byte: seconds left).
type Entry struct {
	Peer  Peer
	Extra []byte
}

// Manifest is the door part of the coordinator's signed manifest.
type Manifest struct {
	CallID                string
	Starter               Node
	Salt                  [16]byte
	Seq, Epoch            uint64
	Seats, Removed, Grace []Entry
}

var extraLen = [3]int{8, 2, 1}

func sorted(e []Entry) []Entry {
	out := append([]Entry(nil), e...)
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].Peer[:], out[j].Peer[:]) < 0 })
	return out
}

// Bytes encodes the manifest; every list is sorted by peer. nil when a list is too long.
func (m Manifest) Bytes() []byte {
	if len(m.CallID) > maxCallIDLen {
		return nil
	}
	var b bytes.Buffer
	b.WriteString(manifestMagic)
	b.WriteByte(ticketVer)
	b.Write(lp8(m.CallID))
	b.Write(m.Starter[:])
	b.Write(m.Salt[:])
	b.Write(binary.BigEndian.AppendUint64(nil, m.Seq))
	b.Write(binary.BigEndian.AppendUint64(nil, m.Epoch))
	for i, list := range [][]Entry{m.Seats, m.Removed, m.Grace} {
		if len(list) > maxManifestN {
			return nil
		}
		b.WriteByte(byte(len(list)))
		for _, e := range sorted(list) {
			if len(e.Extra) != extraLen[i] {
				return nil
			}
			b.Write(e.Peer[:])
			b.Write(e.Extra)
		}
	}
	return b.Bytes()
}

// Sign signs the manifest with the coordinator's device key.
func (m Manifest) Sign(priv ed25519.PrivateKey) []byte {
	return ed25519.Sign(priv, append([]byte(manifestDomain), m.Bytes()...))
}

// SignWith is Sign for a signer that holds its key elsewhere (the call layer's signer).
func (m Manifest) SignWith(sign func([]byte) ([]byte, error)) []byte {
	b := m.Bytes()
	if b == nil || sign == nil {
		return nil
	}
	sig, err := sign(append([]byte(manifestDomain), b...))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil
	}
	return sig
}

// Blob is what a signed manifest travels as: the bytes followed by the 64-byte signature.
func Blob(b, sig []byte) []byte { return append(append([]byte(nil), b...), sig...) }

// SplitBlob splits a blob into the manifest bytes and the signature.
func SplitBlob(blob []byte) (b, sig []byte, ok bool) {
	if len(blob) <= ed25519.SignatureSize {
		return nil, nil, false
	}
	n := len(blob) - ed25519.SignatureSize
	return blob[:n], blob[n:], true
}

// VerifyManifest checks a signature over the manifest bytes.
func VerifyManifest(pub ed25519.PublicKey, b, sig []byte) bool {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pub, append([]byte(manifestDomain), b...), sig)
}

var errManifest = errors.New("door: malformed manifest")

// ParseManifest reads the bytes of a manifest strictly.
func ParseManifest(b []byte) (Manifest, error) {
	var m Manifest
	p := b
	take := func(n int) []byte {
		if len(p) < n {
			return nil
		}
		x := p[:n]
		p = p[n:]
		return x
	}
	if !bytes.Equal(take(4), []byte(manifestMagic)) {
		return m, errManifest
	}
	if v := take(1); v == nil || v[0] != ticketVer {
		return m, errManifest
	}
	l := take(1)
	if l == nil || int(l[0]) > maxCallIDLen {
		return m, errManifest
	}
	id := take(int(l[0]))
	if id == nil && l[0] != 0 {
		return m, errManifest
	}
	m.CallID = string(id)
	st, sl, sq, ep := take(32), take(16), take(8), take(8)
	if st == nil || sl == nil || sq == nil || ep == nil {
		return m, errManifest
	}
	copy(m.Starter[:], st)
	copy(m.Salt[:], sl)
	m.Seq, m.Epoch = binary.BigEndian.Uint64(sq), binary.BigEndian.Uint64(ep)
	lists := []*[]Entry{&m.Seats, &m.Removed, &m.Grace}
	for i, dst := range lists {
		n := take(1)
		if n == nil || int(n[0]) > maxManifestN {
			return m, errManifest
		}
		for j := 0; j < int(n[0]); j++ {
			pe, ex := take(32), take(extraLen[i])
			if pe == nil || ex == nil {
				return m, errManifest
			}
			var e Entry
			copy(e.Peer[:], pe)
			e.Extra = append([]byte(nil), ex...)
			*dst = append(*dst, e)
		}
	}
	if len(p) != 0 {
		return m, errManifest
	}
	return m, nil
}

// ---------------------------------------------------------------------------------------------
// Electing a coordinator, and finding one

// Alive is an `alive` a knocker has seen, whose sender named its own device as the coordinator.
type Alive struct {
	Peer Peer
	At   time.Time
}

const (
	aliveWindow = 90 * time.Second
	roundSize   = 4
	maxRounds   = 3
)

// Candidates lists whom a knocker asks, in rounds of up to 4 asked at once, at most 3 rounds: the
// starter's d and the newest manifest's d first, then every distinct device named by its own `alive` in
// the last 90 s, newest first.
func Candidates(starterD, manifestD *Peer, seen []Alive, now time.Time) [][]Peer {
	var order []Peer
	have := map[Peer]bool{}
	add := func(p Peer) {
		if !have[p] && len(order) < roundSize*maxRounds {
			have[p] = true
			order = append(order, p)
		}
	}
	if starterD != nil {
		add(*starterD)
	}
	if manifestD != nil {
		add(*manifestD)
	}
	newest := map[Peer]time.Time{}
	for _, a := range seen {
		if now.Sub(a.At) > aliveWindow {
			continue
		}
		if t, ok := newest[a.Peer]; !ok || a.At.After(t) {
			newest[a.Peer] = a.At
		}
	}
	devs := make([]Peer, 0, len(newest))
	for p := range newest {
		devs = append(devs, p)
	}
	sort.Slice(devs, func(i, j int) bool {
		if !newest[devs[i]].Equal(newest[devs[j]]) {
			return newest[devs[i]].After(newest[devs[j]])
		}
		return bytes.Compare(devs[i][:], devs[j][:]) < 0
	})
	for _, p := range devs {
		add(p)
	}
	var rounds [][]Peer
	for i := 0; i < len(order); i += roundSize {
		j := i + roundSize
		if j > len(order) {
			j = len(order)
		}
		rounds = append(rounds, order[i:j])
	}
	return rounds
}

// SignChallenge signs the answer to a door_ask with the coordinator's device key; dk is that key's akey.
func SignChallenge(priv ed25519.PrivateKey, callID string, peer Peer, ch [16]byte) (dk, sig []byte) {
	pub := priv.Public().(ed25519.PublicKey)
	dk = append([]byte{1}, pub...)
	return dk, ed25519.Sign(priv, challengeBytes(callID, peer, ch))
}

func challengeBytes(callID string, peer Peer, ch [16]byte) []byte {
	b := append([]byte(challengeDomain), lp8(callID)...)
	b = append(b, peer[:]...)
	return append(b, ch[:]...)
}

// VerifyChallenge checks an answer: dk must be the key of the device that was asked.
func VerifyChallenge(asked Peer, dk, sig []byte, callID string, peer Peer, ch [16]byte) bool {
	if len(dk) != 33 || dk[0] != 1 || len(sig) != ed25519.SignatureSize || len(callID) > maxCallIDLen {
		return false
	}
	if sha256.Sum256(dk) != asked {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(dk[1:]), challengeBytes(callID, peer, ch), sig)
}

// ---------------------------------------------------------------------------------------------
// The wire

// Msg is a door announcement read strictly.
type Msg struct {
	K, G, R, C string
	D, F, SL   string
	KP, CH, TK string
	DV         int
	HasDV      bool
}

var knownKeys = map[string]bool{"v": true, "k": true, "g": true, "r": true, "c": true, "o": true, "d": true, "f": true,
	"t": true, "p": true, "x": true, "s": true, "e": true, "dv": true, "sl": true, "kp": true, "ch": true, "tk": true, "wv": true, "wk": true, "sk": true, "sv": true, "sn": true, "sm": true, "sr": true,
	"ag": true, "lv": true, "nm": true, "nc": true}

// ExactKeys says whether every member of a call announcement that matches a registry key up to case is
// written exactly as the registry has it. Go's decoder reads keys without regard to case, so any reader
// that decodes into a struct must ask this first and drop the message when it is false.
func ExactKeys(md string) bool {
	if !strings.HasPrefix(md, prefix) {
		return true
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(md[len(prefix):]), &raw) != nil {
		return true // not ours to judge: the caller's own parse refuses it
	}
	for k := range raw {
		if !knownKeys[k] && knownKeys[strings.ToLower(k)] {
			return false
		}
	}
	return true
}

// DecodeMsg reads a call announcement of the door's kinds. A key must be written exactly as in the
// registry: a known member under another case drops the message whole (Go's decoder would not).
func DecodeMsg(md string) (Msg, bool) {
	var m Msg
	if len(md) > maxMetadata || !strings.HasPrefix(md, prefix) {
		return m, false
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(md[len(prefix):]), &raw) != nil {
		return m, false
	}
	for k := range raw {
		if !knownKeys[k] && knownKeys[strings.ToLower(k)] {
			return m, false
		}
	}
	str := func(key string, into *string) bool {
		r, ok := raw[key]
		if !ok {
			return true
		}
		return json.Unmarshal(r, into) == nil
	}
	var v int
	if r, ok := raw["v"]; !ok || json.Unmarshal(r, &v) != nil || v != 1 {
		return m, false
	}
	if !str("k", &m.K) || !str("g", &m.G) || !str("r", &m.R) || !str("c", &m.C) || !str("d", &m.D) || !str("f", &m.F) ||
		!str("sl", &m.SL) || !str("kp", &m.KP) || !str("ch", &m.CH) || !str("tk", &m.TK) {
		return m, false
	}
	if r, ok := raw["dv"]; ok {
		if json.Unmarshal(r, &m.DV) != nil || m.DV < 1 {
			return m, false
		}
		m.HasDV = true
	}
	if m.G == "" || len(m.G) > maxName || len(m.R) > maxName || len(m.C) > 128 {
		return m, false
	}
	door := strings.HasPrefix(m.C, IDPrefix)
	switch m.K {
	case "call", "alive":
		if door != m.HasDV {
			return m, false // the form d1. and dv go together
		}
		if door {
			if !ValidID(m.C) || !isHex(m.F, 64) || !isHex(m.SL, 32) || m.D != "" && !isHex(m.D, 64) || m.K == "call" && m.D == "" {
				return m, false
			}
		}
	case "leave", "end":
	case "knock":
		if _, okc := ParseOffers(m.CH); !ValidID(m.C) || !isHex(m.KP, 64) || !okc {
			return m, false
		}
	case "knockcancel":
		if !ValidID(m.C) {
			return m, false
		}
	case "admit":
		if !ValidID(m.C) || m.TK == "" || len(m.TK) > maxTK {
			return m, false
		}
	default:
		return m, false
	}
	return m, true
}

// ---------------------------------------------------------------------------------------------
// test hooks

func (d *Door) dropSeat(p Peer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.seat, p)
}

func (d *Door) injectChallenge(p Peer, ch [16]byte, age time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.chs[p] = &challenge{ch: ch, at: d.now().Add(-age), node: Node{}}
}

func (d *Door) outstandingOf(n Node) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.countOf(n)
}

func (d *Door) outstanding() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.chs)
}

func (k *Knocks) stateSize() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.wait) + len(k.last)
}

// RemovedKeep is how long a peer that left or was kicked stays in the manifest's removed journal.
const RemovedKeep = 120 * time.Second

// Snapshot is the door's part of the coordinator's manifest: the seats with the fingerprint of each one's
// key, the journal of peers that left or were kicked in the last 120 s (with the seconds since), and the
// return graces (with the seconds left). seq and epoch are the coordinator's.
func (d *Door) Snapshot(seq, epoch uint64) Manifest {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.pruneGrace(now)
	m := Manifest{CallID: d.cfg.CallID, Starter: d.cfg.Starter, Salt: d.cfg.Salt, Seq: seq, Epoch: epoch}
	for p, s := range d.seat {
		m.Seats = append(m.Seats, Entry{Peer: p, Extra: append([]byte(nil), s.fp[:]...)})
	}
	for p, t := range d.gone {
		age := now.Sub(t)
		if age > RemovedKeep {
			delete(d.gone, p)
			continue
		}
		m.Removed = append(m.Removed, Entry{Peer: p, Extra: []byte{byte(int(age.Seconds()) >> 8), byte(int(age.Seconds()))}})
	}
	for p, g := range d.gr {
		left := int(g.until.Sub(now).Seconds())
		if left < 0 {
			left = 0
		}
		if left > 255 {
			left = 255
		}
		m.Grace = append(m.Grace, Entry{Peer: p, Extra: []byte{byte(left)}})
	}
	return m
}

// Restore makes the door of a new coordinator from the newest signed manifest it holds: the seats minus
// everyone the removed journal names, the graces with the seconds that are left, and the journal itself
// (so a peer a stale manifest still lists as seated cannot come back). nodeOf says whose account a device is;
// a seat it cannot place is dropped. Challenges are not carried over: the new coordinator issues its own.
func (d *Door) Restore(m Manifest, nodeOf func(Peer) (Node, bool)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	removed := map[Peer]bool{}
	for _, e := range m.Removed {
		removed[e.Peer] = true
		age := time.Duration(int(e.Extra[0])<<8|int(e.Extra[1])) * time.Second
		d.gone[e.Peer] = now.Add(-age)
	}
	for _, e := range m.Seats {
		if removed[e.Peer] {
			continue
		}
		if n, ok := nodeOf(e.Peer); ok {
			var fp [8]byte
			copy(fp[:], e.Extra)
			d.seat[e.Peer] = &seat{node: n, fp: fp}
		}
	}
	for _, e := range m.Grace {
		if removed[e.Peer] {
			continue
		}
		if n, ok := nodeOf(e.Peer); ok {
			d.gr[e.Peer] = graced{seat: seat{node: n}, until: now.Add(time.Duration(e.Extra[0]) * time.Second)}
		}
	}
}

// Adopt seats a peer a new coordinator knows to be a member of the call although no manifest it holds
// lists it (it joined after the last one). A peer in the removed journal is not adopted.
func (d *Door) Adopt(p Peer, n Node, sk []byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, gone := d.gone[p]; gone {
		return
	}
	if _, in := d.seat[p]; !in && len(d.seat) < maxSeats {
		d.seat[p] = &seat{node: n, fp: SKFingerprint(sk)}
	}
}

// InjectClockStepForTest is for the tests of the layer above: it lets a test step past the spacing of one
// ticket join per peer without waiting for the clock. It does nothing in production.
func (d *Door) InjectClockStepForTest(step time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for p := range d.lastJoin {
		d.lastJoin[p] = d.lastJoin[p].Add(-step)
	}
}
