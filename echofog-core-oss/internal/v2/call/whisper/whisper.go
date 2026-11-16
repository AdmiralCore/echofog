// Package whisper is the whisper of a voice room (docs/protocol/v2/vwhisper.md): audio that one member
// of a call sends to one other member, sealed with a pair key that only the two hold, on the end-to-end
// session between their devices and never through the call's tree.
//
// The pair key K is drawn by the whisperer for one press and sealed to the target's per-call whisper
// key; the audio rides in fixed 150-byte datagrams sealed under a key derived from K. The receiver is
// the judge of every limit and drops what fails without an answer (AD20).
package whisper

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Wire sizes and limits (vwhisper.md §5, §8).
const (
	DatagramLen = 150
	KindOffer   = 1
	KindUnit    = 2
	MaxOpus     = 120
	EndMarker   = 0xFF
	MaxDuration = 60 * time.Second

	plainLen = 121

	sealLabel = "echofog/vwhisper/seal"
	unitLabel = "echofog/vwhisper/unit"

	maxSkew         = 30 * time.Second
	silenceEnd      = 2 * time.Second
	startEvery      = 5 * time.Second
	budgetWindow    = 10 * time.Minute
	budgetMax       = 180 * time.Second
	seenFor         = 90 * time.Second
	maxPlaying      = 2
	maxActive       = 8
	maxSeen         = 256
	maxPeers        = 1024
	peerDatagrams   = 120.0 // per second, burst one second
	offerBurst      = 3.0
	offerRefill     = 0.6 // per second: 3 per 5 s
	unitsPerSecond  = 60.0
	maxBudgetEvents = 64
)

// ErrWiped: the sender's keys were wiped.
var ErrWiped = errors.New("whisper: keys wiped")

// ErrFrameSize: an Opus frame longer than 120 bytes.
var ErrFrameSize = errors.New("whisper: Opus frame longer than 120 bytes")

// Params starts one whisper.
type Params struct {
	CallID    string
	Whisperer [32]byte
	Target    [32]byte
	TargetWK  []byte
	Epoch     uint64
	Now       time.Time
}

func info(label, callID string, whisperer, target [32]byte, extra ...[]byte) string {
	b := make([]byte, 0, len(label)+2+len(callID)+64+64)
	b = append(b, label...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(callID)))
	b = append(b, callID...)
	b = append(b, whisperer[:]...)
	b = append(b, target[:]...)
	for _, e := range extra {
		b = append(b, e...)
	}
	return string(b)
}

func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

func gcm(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func unitNonce(seq uint32) []byte {
	var n [12]byte
	binary.BigEndian.PutUint32(n[4:], seq)
	return n[:]
}

func unitAAD(wid []byte, seq uint32) []byte {
	b := append([]byte(unitLabel), wid...)
	return binary.BigEndian.AppendUint32(b, seq)
}

// Sender is the whisperer's side of one whisper.
type Sender struct {
	mu    sync.Mutex
	wid   [8]byte
	offer []byte
	unit  cipher.AEAD
	seq   uint32
	done  bool
}

// NewSender draws a pair key and seals it to the target's whisper key.
func NewSender(p Params) (*Sender, error) {
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	var wid [8]byte
	var k [32]byte
	var nonce [12]byte
	for _, b := range [][]byte{wid[:], k[:], nonce[:]} {
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
	}
	snd, err := newSender(p, eph, wid, k, nonce)
	for i := range k {
		k[i] = 0
	}
	return snd, err
}

// newSender is NewSender with its randomness given (the vectors fix it).
func newSender(p Params, eph *ecdh.PrivateKey, wid [8]byte, k [32]byte, nonce [12]byte) (*Sender, error) {
	pub, err := ecdh.X25519().NewPublicKey(p.TargetWK)
	if err != nil {
		return nil, fmt.Errorf("whisper: target key: %w", err)
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		return nil, err
	}
	t := uint64(p.Now.UnixMilli())
	sealKey, err := hkdf.Key(sha256.New, shared, nil, info(sealLabel, p.CallID, p.Whisperer, p.Target, p.TargetWK, wid[:], u64(p.Epoch)), 32)
	if err != nil {
		return nil, err
	}
	sa, err := gcm(sealKey)
	if err != nil {
		return nil, err
	}
	aad := append(append(append([]byte(sealLabel), wid[:]...), u64(p.Epoch)...), u64(t)...)
	ct := sa.Seal(nil, nonce[:], k[:], aad) // 48 bytes
	unitKey, err := hkdf.Key(sha256.New, k[:], nil, info(unitLabel, p.CallID, p.Whisperer, p.Target, wid[:]), 32)
	if err != nil {
		return nil, err
	}
	ua, err := gcm(unitKey)
	if err != nil {
		return nil, err
	}
	offer := make([]byte, DatagramLen)
	offer[0] = KindOffer
	copy(offer[1:9], wid[:])
	binary.BigEndian.PutUint64(offer[9:], p.Epoch)
	binary.BigEndian.PutUint64(offer[17:], t)
	copy(offer[25:57], eph.PublicKey().Bytes())
	copy(offer[57:69], nonce[:])
	copy(offer[69:117], ct)
	return &Sender{wid: wid, offer: offer, unit: ua}, nil
}

// WID is the id of this whisper.
func (s *Sender) WID() [8]byte { return s.wid }

// Offer is the 150-byte offer datagram; the same bytes every time.
func (s *Sender) Offer() []byte { return append([]byte(nil), s.offer...) }

// Frame seals one Opus frame (0..120 bytes) into a 150-byte unit.
func (s *Sender) Frame(opus []byte) ([]byte, error) {
	if len(opus) > MaxOpus {
		return nil, ErrFrameSize
	}
	plain := make([]byte, plainLen)
	plain[0] = byte(len(opus))
	copy(plain[1:], opus)
	return s.seal(plain)
}

// End is the authenticated end marker unit.
func (s *Sender) End() []byte {
	plain := make([]byte, plainLen)
	plain[0] = EndMarker
	u, _ := s.seal(plain)
	return u
}

func (s *Sender) sealPlain(plain []byte) []byte {
	u, _ := s.seal(plain)
	return u
}

func (s *Sender) seal(plain []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done || s.unit == nil {
		return nil, ErrWiped
	}
	if len(plain) != plainLen {
		return nil, ErrFrameSize
	}
	if s.seq == ^uint32(0) {
		return nil, errors.New("whisper: sequence exhausted")
	}
	seq := s.seq
	s.seq++
	out := make([]byte, 0, DatagramLen)
	out = append(out, KindUnit)
	out = append(out, s.wid[:]...)
	out = binary.BigEndian.AppendUint32(out, seq)
	out = s.unit.Seal(out, unitNonce(seq), plain, unitAAD(s.wid[:], seq))
	return out, nil
}

// Wipe forgets the keys: nothing is sealed after it.
func (s *Sender) Wipe() {
	s.mu.Lock()
	s.unit = nil
	s.done = true
	s.mu.Unlock()
}

// NewWhisperKey makes the per-call whisper key a node announces as `wk`.
func NewWhisperKey() (*ecdh.PrivateKey, error) { return ecdh.X25519().GenerateKey(rand.Reader) }

// EndReason says why a whisper ended on the receiving side.
type EndReason int

const (
	EndMarkerSeen EndReason = iota + 1
	EndSilence
	EndLimit
	EndForced
)

// Event is a whisper starting or ending on the receiving side.
type Event struct {
	From   [32]byte
	WID    [8]byte
	Reason EndReason
}

// Config wires a Receiver.
type Config struct {
	// Self is this node's device ID as the session knows it.
	Self [32]byte
	// CallID is the id of the call this node is in ("" when in none).
	CallID func() string
	// Key is this call's whisper key (nil when there is none).
	Key func() *ecdh.PrivateKey
	// Epoch is the key epoch of the call.
	Epoch func() uint64
	// Now is the corrected clock (AD13).
	Now func() time.Time
	// Admit is the cheap state of vwhisper.md §8 step 2: member, announced, not blocked, may speak,
	// not muted, the room's switch, the node's own state. It runs for offers only.
	Admit   func(peer [32]byte) bool
	OnStart func(Event)
	OnFrame func(from [32]byte, wid [8]byte, opus []byte)
	OnEnd   func(Event)
}

// Stats counts what a Receiver dropped.
type Stats struct {
	Accepted, DroppedShape, DroppedAdmit, DroppedRate, DroppedLimit, DroppedBad, DroppedKnown uint64
	Active, Seen                                                                              int
}

type bucket struct {
	tokens float64
	at     time.Time
}

func (b *bucket) take(now time.Time, burst, perSec float64) bool {
	if b.at.IsZero() {
		b.tokens, b.at = burst, now
	}
	if el := now.Sub(b.at); el > 0 {
		b.tokens = min(burst, b.tokens+perSec*el.Seconds())
		b.at = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

type wkey struct {
	peer [32]byte
	wid  [8]byte
}

type peerState struct {
	dgrams, offers bucket
	used           time.Time
}

type played struct {
	start time.Time
	end   time.Time // zero while it goes on
}

type active struct {
	key      wkey
	aead     cipher.AEAD
	started  time.Time
	last     time.Time
	highest  uint32
	bitmap   uint64
	hasSeq   bool
	units    bucket
	finished bool
}

// Receiver is the target's side: it is the judge of every limit.
type Receiver struct {
	cfg Config

	mu     sync.Mutex
	peers  map[[32]byte]*peerState
	act    map[wkey]*active
	seen   map[wkey]time.Time
	starts map[[32]byte]time.Time
	spent  map[[32]byte][]played
	stats  Stats
}

// NewReceiver returns a receiver.
func NewReceiver(cfg Config) *Receiver {
	return &Receiver{cfg: cfg, peers: map[[32]byte]*peerState{}, act: map[wkey]*active{}, seen: map[wkey]time.Time{},
		starts: map[[32]byte]time.Time{}, spent: map[[32]byte][]played{}}
}

func (r *Receiver) now() time.Time {
	if r.cfg.Now != nil {
		return r.cfg.Now()
	}
	return time.Now()
}

// Handle takes one CALL_WHISPER datagram from the session peer. The order of the checks is the
// cheapest first and the crypto last (vwhisper.md §8).
func (r *Receiver) Handle(peer [32]byte, payload []byte) {
	now := r.now()
	var after []func()
	r.mu.Lock()
	r.handle(peer, payload, now, &after)
	r.mu.Unlock()
	for _, f := range after {
		f()
	}
}

func (r *Receiver) peerState(peer [32]byte, now time.Time) *peerState {
	p := r.peers[peer]
	if p == nil {
		if len(r.peers) >= maxPeers {
			var oldest [32]byte
			var oat time.Time
			first := true
			for k, v := range r.peers {
				if first || v.used.Before(oat) {
					oldest, oat, first = k, v.used, false
				}
			}
			delete(r.peers, oldest)
		}
		p = &peerState{}
		r.peers[peer] = p
	}
	p.used = now
	return p
}

func (r *Receiver) handle(peer [32]byte, payload []byte, now time.Time, after *[]func()) {
	ps := r.peerState(peer, now)
	if !ps.dgrams.take(now, peerDatagrams, peerDatagrams) {
		r.stats.DroppedRate++
		return
	}
	if len(payload) != DatagramLen || (payload[0] != KindOffer && payload[0] != KindUnit) {
		r.stats.DroppedShape++
		return
	}
	var wid [8]byte
	copy(wid[:], payload[1:9])
	key := wkey{peer, wid}
	if payload[0] == KindUnit {
		r.unit(key, payload, now, after)
		return
	}
	r.offer(peer, key, ps, payload, now, after)
}

func (r *Receiver) offer(peer [32]byte, key wkey, ps *peerState, payload []byte, now time.Time, after *[]func()) {
	if r.cfg.CallID == nil || r.cfg.Key == nil || r.cfg.Admit == nil {
		r.stats.DroppedAdmit++
		return
	}
	callID, k := r.cfg.CallID(), r.cfg.Key()
	if callID == "" || k == nil || !r.cfg.Admit(peer) {
		r.stats.DroppedAdmit++
		return
	}
	// a repeat of an offer already held costs no token and no crypto
	if _, ok := r.act[key]; ok {
		r.stats.DroppedKnown++
		return
	}
	if _, ok := r.seen[key]; ok {
		r.stats.DroppedKnown++
		return
	}
	if !ps.offers.take(now, offerBurst, offerRefill) {
		r.stats.DroppedRate++
		return
	}
	ep := binary.BigEndian.Uint64(payload[9:])
	t := time.UnixMilli(int64(binary.BigEndian.Uint64(payload[17:])))
	if d := now.Sub(t); d > maxSkew || d < -maxSkew {
		r.stats.DroppedBad++
		return
	}
	var cur uint64
	if r.cfg.Epoch != nil {
		cur = r.cfg.Epoch()
	}
	if ep != cur && ep+1 != cur && ep != cur+1 { // a sender may know the next epoch one switch before this node
		r.stats.DroppedBad++
		return
	}
	if len(r.seen) >= maxSeen || len(r.act) >= maxActive {
		r.stats.DroppedLimit++
		return
	}
	if last, ok := r.starts[peer]; ok && now.Sub(last) < startEvery {
		r.stats.DroppedLimit++
		return
	}
	if r.playedFor(peer, now) >= budgetMax || len(r.act) >= maxPlaying {
		r.stats.DroppedLimit++
		return
	}
	// the first crypto
	pub, err := ecdh.X25519().NewPublicKey(payload[25:57])
	if err != nil {
		r.stats.DroppedBad++
		return
	}
	shared, err := k.ECDH(pub)
	if err != nil {
		r.stats.DroppedBad++
		return
	}
	wkPub := k.PublicKey().Bytes()
	sealKey, err := hkdf.Key(sha256.New, shared, nil, info(sealLabel, callID, peer, r.cfg.Self, wkPub, key.wid[:], u64(ep)), 32)
	if err != nil {
		r.stats.DroppedBad++
		return
	}
	sa, err := gcm(sealKey)
	if err != nil {
		r.stats.DroppedBad++
		return
	}
	aad := append(append(append([]byte(sealLabel), key.wid[:]...), u64(ep)...), payload[17:25]...)
	kk, err := sa.Open(nil, payload[57:69], payload[69:117], aad)
	if err != nil || len(kk) != 32 {
		r.stats.DroppedBad++
		return
	}
	unitKey, err := hkdf.Key(sha256.New, kk, nil, info(unitLabel, callID, peer, r.cfg.Self, key.wid[:]), 32)
	for i := range kk {
		kk[i] = 0
	}
	if err != nil {
		r.stats.DroppedBad++
		return
	}
	ua, err := gcm(unitKey)
	if err != nil {
		r.stats.DroppedBad++
		return
	}
	r.seen[key] = now
	r.starts[peer] = now
	r.act[key] = &active{key: key, aead: ua, started: now, last: now}
	r.spent[peer] = append(r.spent[peer], played{start: now})
	r.stats.Accepted++
	if cb := r.cfg.OnStart; cb != nil {
		ev := Event{From: peer, WID: key.wid}
		*after = append(*after, func() { cb(ev) })
	}
}

func (r *Receiver) unit(key wkey, payload []byte, now time.Time, after *[]func()) {
	a := r.act[key]
	if a == nil {
		r.stats.DroppedKnown++
		return
	}
	if now.Sub(a.started) >= MaxDuration {
		r.end(a, EndLimit, now, after)
		r.stats.DroppedLimit++
		return
	}
	if !a.units.take(now, unitsPerSecond, unitsPerSecond) {
		r.stats.DroppedRate++
		return
	}
	seq := binary.BigEndian.Uint32(payload[9:])
	plain, err := a.aead.Open(nil, unitNonce(seq), payload[13:], unitAAD(key.wid[:], seq))
	if err != nil || len(plain) != plainLen {
		r.stats.DroppedBad++
		return
	}
	// the window moves only after the unit opened
	if !r.window(a, seq) {
		r.stats.DroppedKnown++
		return
	}
	l := int(plain[0])
	if l == EndMarker {
		for _, b := range plain[1:] {
			if b != 0 {
				r.stats.DroppedBad++
				return
			}
		}
		r.end(a, EndMarkerSeen, now, after)
		return
	}
	if l > MaxOpus {
		r.stats.DroppedBad++
		return
	}
	for _, b := range plain[1+l:] {
		if b != 0 {
			r.stats.DroppedBad++
			return
		}
	}
	a.last = now
	r.stats.Accepted++
	if cb := r.cfg.OnFrame; cb != nil {
		opus := append([]byte(nil), plain[1:1+l]...)
		from, wid := key.peer, key.wid
		*after = append(*after, func() { cb(from, wid, opus) })
	}
}

// window marks seq in the 64-unit replay window; false means a replay or too old.
func (r *Receiver) window(a *active, seq uint32) bool {
	if !a.hasSeq {
		a.hasSeq, a.highest, a.bitmap = true, seq, 1
		return true
	}
	switch {
	case seq > a.highest:
		if shift := seq - a.highest; shift >= 64 {
			a.bitmap = 0
		} else {
			a.bitmap <<= shift
		}
		a.bitmap |= 1
		a.highest = seq
		return true
	case a.highest-seq >= 64:
		return false
	}
	bit := uint64(1) << (a.highest - seq)
	if a.bitmap&bit != 0 {
		return false
	}
	a.bitmap |= bit
	return true
}

func (r *Receiver) playedFor(peer [32]byte, now time.Time) time.Duration {
	var sum time.Duration
	for _, p := range r.spent[peer] {
		end := p.end
		if end.IsZero() {
			end = now
		}
		if now.Sub(end) > budgetWindow {
			continue
		}
		sum += end.Sub(p.start)
	}
	return sum
}

func (r *Receiver) end(a *active, why EndReason, now time.Time, after *[]func()) {
	if a.finished {
		return
	}
	a.finished = true
	delete(r.act, a.key)
	list := r.spent[a.key.peer]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].start.Equal(a.started) && list[i].end.IsZero() {
			list[i].end = now
			break
		}
	}
	if cb := r.cfg.OnEnd; cb != nil {
		ev := Event{From: a.key.peer, WID: a.key.wid, Reason: why}
		*after = append(*after, func() { cb(ev) })
	}
}

// Tick ends whispers by silence or by the time limit and forgets old state.
func (r *Receiver) Tick() {
	now := r.now()
	var after []func()
	r.mu.Lock()
	for _, a := range r.act {
		switch {
		case now.Sub(a.started) >= MaxDuration:
			r.end(a, EndLimit, now, &after)
		case now.Sub(a.last) >= silenceEnd:
			r.end(a, EndSilence, now, &after)
		}
	}
	for k, at := range r.seen {
		if now.Sub(at) > seenFor {
			delete(r.seen, k)
		}
	}
	for p, at := range r.starts {
		if now.Sub(at) > budgetWindow {
			delete(r.starts, p)
		}
	}
	for p, list := range r.spent {
		keep := list[:0]
		for _, e := range list {
			if e.end.IsZero() || now.Sub(e.end) <= budgetWindow {
				keep = append(keep, e)
			}
		}
		if len(keep) > maxBudgetEvents {
			keep = keep[len(keep)-maxBudgetEvents:]
		}
		if len(keep) == 0 {
			delete(r.spent, p)
		} else {
			r.spent[p] = keep
		}
	}
	r.mu.Unlock()
	for _, f := range after {
		f()
	}
}

// EndFrom ends every whisper of a peer (it left, was removed, or the switch went off).
func (r *Receiver) EndFrom(peer [32]byte) {
	now := r.now()
	var after []func()
	r.mu.Lock()
	for _, a := range r.act {
		if a.key.peer == peer {
			r.end(a, EndForced, now, &after)
		}
	}
	r.mu.Unlock()
	for _, f := range after {
		f()
	}
}

// EndAll ends every whisper and wipes the state.
func (r *Receiver) EndAll() {
	now := r.now()
	var after []func()
	r.mu.Lock()
	for _, a := range r.act {
		r.end(a, EndForced, now, &after)
	}
	r.seen = map[wkey]time.Time{}
	r.starts = map[[32]byte]time.Time{}
	r.spent = map[[32]byte][]played{}
	r.peers = map[[32]byte]*peerState{}
	r.mu.Unlock()
	for _, f := range after {
		f()
	}
}

// Stats returns the counters.
func (r *Receiver) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.stats
	s.Active, s.Seen = len(r.act), len(r.seen)
	return s
}

// ActivePeers lists the session peers that have a whisper going on: the app asks again whether each is still
// admitted (vwhisper.md §7).
func (r *Receiver) ActivePeers() [][32]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [][32]byte
	seen := map[[32]byte]bool{}
	for k := range r.act {
		if !seen[k.peer] {
			seen[k.peer] = true
			out = append(out, k.peer)
		}
	}
	return out
}
