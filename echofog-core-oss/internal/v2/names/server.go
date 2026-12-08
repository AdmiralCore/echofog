package names

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/store"
)

const (
	renameEvery = 30 * 24 * time.Hour
	quarantine  = 90 * 24 * time.Hour
	issuedSkew  = 10 * time.Minute

	queueLife         = 24 * time.Hour
	defaultQueueAfter = 1000
	defaultQueueCap   = 10000
	defaultPerSecond  = 50
	// renewalsPerHour is what one account may renew its name: far above what the app sends, and a
	// bound on what a puzzle of renewalBits can make the server write
	renewalsPerHour = 10

	renewalBits = 12
	lookupBits  = 14
	searchBits  = 16
	maxBits     = 26

	minPrefix   = 3
	maxFound    = 20
	searchPages = 20
	searchPage  = 100
)

// Config wires a name server. KV, Key and Device are required.
type Config struct {
	KV store.KV
	// Key is the names key; Device the device ID of the node, which claims name.
	Key    *keys.Signer
	Device [32]byte
	// Now is the node's corrected clock; nil means time.Now.
	Now func() time.Time
	// IsRelay and EntryLine say what the signed list names; nil refuses every contact link.
	IsRelay   func(node [32]byte) bool
	EntryLine func(line string) bool
	// Reserved is what the operator adds to the reserved names.
	Reserved []string
	// QueueAfter new names in an hour make the next claim wait; QueueCap bounds the waiting ones;
	// PerSecond bounds lookups and searches together; MaxBits caps every puzzle. Zero: the defaults.
	QueueAfter, QueueCap, PerSecond int
	MaxBits                         uint32
	Log                             *slog.Logger
}

// ErrBadName is the operator giving what is no name.
var ErrBadName = errors.New("names: not a name")

// Server is the directory of one primary name server.
type Server struct {
	cfg   Config
	batch store.Batcher

	mu sync.Mutex
	// fresh are the times new names were taken in the last hour.
	fresh   []time.Time
	second  int64
	asked   int
	lastSeq uint64
	// queueLen is how many claims wait.
	queueLen int

	streams streams
}

// Answer is what a claim or a lookup is told.
type Answer struct {
	Status  uint32
	RetryAt uint64
	Record  []byte
}

// Found is what a search is told.
type Found struct {
	Names   []string
	More    bool
	Status  uint32
	RetryAt uint64
}

// entry is a name, stored by its skeleton.
type entry struct {
	Name     string
	Account  []byte
	Claim    []byte // the newest claim; empty once released
	Since    uint64
	Issued   uint64
	Released uint64 // when, 0 while held
	Removed  bool   // by the operator
	Findable bool
}

func (e *entry) live(now time.Time) bool {
	return e.Released == 0 && now.Before(time.Unix(int64(e.Issued), 0).Add(Term))
}

// freeAt is when another account may take the name.
func (e *entry) freeAt() time.Time {
	if e.Released != 0 {
		return time.Unix(int64(e.Released), 0).Add(quarantine)
	}
	return time.Unix(int64(e.Issued), 0).Add(Term + quarantine)
}

// account is what is kept of an account for good.
type account struct {
	Highest   uint64 // issued of the newest claim taken
	Last      []byte // its hash
	FromQueue bool   // it was taken from the queue
	Held      string // the name last held
	Renamed   uint64
	Waiting   uint64 // its place in the queue, 0 none
	// Renewals counts the renewals of the hour that began at Since
	Renewals int
	Since    uint64
}

type waiting struct {
	Claim []byte
	At    uint64
}

// held marks, by skeleton, a name somebody waits for.
type held struct{ Seq uint64 }

// New returns the server over its store.
func New(cfg Config) (*Server, error) {
	if cfg.KV == nil || cfg.Key == nil || cfg.Device == [32]byte{} {
		return nil, errors.New("names: store, key and device are required")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.IsRelay == nil {
		cfg.IsRelay = func([32]byte) bool { return false }
	}
	if cfg.EntryLine == nil {
		cfg.EntryLine = func(string) bool { return false }
	}
	if cfg.QueueAfter <= 0 {
		cfg.QueueAfter = defaultQueueAfter
	}
	if cfg.QueueCap <= 0 {
		cfg.QueueCap = defaultQueueCap
	}
	if cfg.PerSecond <= 0 {
		cfg.PerSecond = defaultPerSecond
	}
	if cfg.MaxBits == 0 || cfg.MaxBits > maxBits {
		cfg.MaxBits = maxBits
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	batch, ok := cfg.KV.(store.Batcher)
	if !ok {
		return nil, errors.New("names: the store must write several keys at once")
	}
	s := &Server{cfg: cfg, batch: batch}
	var after []byte
	for {
		page, err := cfg.KV.ScanFrom([]byte("q/"), after, store.MaxScanLimit)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			return s, nil
		}
		s.queueLen += len(page)
		after = page[len(page)-1].Key
		s.lastSeq = binary.BigEndian.Uint64(after[2:])
	}
}

// tx is one change of the store: what it writes is kept aside and written at once, or not at all.
// A record that cannot be read is not an absent one: after such a failure nothing is written.
type tx struct {
	s       *Server
	pending map[string][]byte // nil: delete
	err     error
	queued  int         // the change of queueLen
	fresh   []time.Time // names taken
}

func (s *Server) begin() *tx { return &tx{s: s, pending: map[string][]byte{}} }

// read reports whether there is a record under key and reads it into v.
func (t *tx) read(key string, v any) bool {
	b, ok := t.pending[key]
	if ok && b == nil {
		return false
	}
	if !ok {
		var err error
		if b, err = t.s.cfg.KV.Get([]byte(key)); err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				t.fail(err)
			}
			return false
		}
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.fail(errors.New("names: a damaged record"))
		return false
	}
	return true
}

func (t *tx) fail(err error) {
	if t.err == nil {
		t.err = err
	}
}

func (t *tx) write(key string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		t.fail(err)
		return
	}
	t.pending[key] = b
}

func (t *tx) drop(key string) { t.pending[key] = nil }

// commit writes the change. An error means that none of it is kept.
func (t *tx) commit() error {
	if t.err == nil && len(t.pending) > 0 {
		var sets []store.Entry
		var deletes [][]byte
		for key, value := range t.pending {
			if value == nil {
				deletes = append(deletes, []byte(key))
			} else {
				sets = append(sets, store.Entry{Key: []byte(key), Value: value})
			}
		}
		t.err = t.s.batch.ApplyBatch(sets, deletes)
	}
	if t.err != nil {
		t.s.cfg.Log.Warn("names: the store", "err", t.err)
		return t.err
	}
	t.s.queueLen += t.queued
	t.s.fresh = append(t.s.fresh, t.fresh...)
	return nil
}

func accountKey(k keys.AKey) string {
	id := k.ID()
	return "a/" + string(id[:])
}

func queueKey(seq uint64) string { return string(binary.BigEndian.AppendUint64([]byte("q/"), seq)) }

func (t *tx) account(k keys.AKey) account {
	var a account
	if !t.read(accountKey(k), &a) {
		return account{}
	}
	return a
}

func (t *tx) entry(name string) *entry {
	e := &entry{}
	if !t.read("s/"+Skeleton(name), e) {
		return nil
	}
	return e
}

// held is the name the account holds now, nil when none.
func (t *tx) held(a account, k keys.AKey, now time.Time) *entry {
	if a.Held == "" {
		return nil
	}
	e := t.entry(a.Held)
	if e == nil || e.Name != a.Held || !k.Equal(e.Account) || !e.live(now) {
		return nil
	}
	return e
}

func (t *tx) put(e *entry) {
	t.write("s/"+Skeleton(e.Name), e)
	if e.Findable && e.Released == 0 {
		t.write("n/"+e.Name, struct{}{})
	} else {
		t.drop("n/" + e.Name)
	}
}

func (t *tx) release(e *entry, now time.Time) {
	e.Released, e.Claim, e.Findable = uint64(now.Unix()), nil, false
	t.put(e)
}

// reserved reports a name the server or its operator keeps back.
func (t *tx) reserved(name string) bool {
	var kept string
	return Reserved(name, t.s.cfg.Reserved) || t.read("r/"+Skeleton(name), &kept)
}

func registrationBits(lastHour int) uint32 {
	bits := uint32(22)
	for _, over := range []int{100, 200, 400, 800} {
		if lastHour > over {
			bits++
		}
	}
	return bits
}

func (s *Server) lastHour(now time.Time) int {
	for len(s.fresh) > 0 && !now.Before(s.fresh[0].Add(time.Hour)) {
		s.fresh = s.fresh[1:]
	}
	return len(s.fresh)
}

// ClaimBits is the difficulty of a new name or a rename now.
func (s *Server) ClaimBits() uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return min(registrationBits(s.lastHour(s.cfg.Now())), s.cfg.MaxBits)
}

// BitsFor is the difficulty this claim has to meet: a claim for the name its account holds, or one
// sent again, takes nothing new and costs less.
func (s *Server) BitsFor(raw []byte) uint32 {
	full := s.ClaimBits()
	c, err := OpenClaim(raw)
	if err != nil {
		return full
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.begin()
	a := t.account(c.Account)
	hash := sha256.Sum256(raw)
	if e := t.held(a, c.Account, s.cfg.Now()); e != nil && e.Name == c.Body.GetName() || bytes.Equal(a.Last, hash[:]) {
		return min(renewalBits, full)
	}
	return full
}

// unqueue removes a waiting claim and the hold on its name.
func (t *tx) unqueue(seq uint64) {
	var w waiting
	if !t.read(queueKey(seq), &w) {
		return
	}
	if c, err := OpenClaim(w.Claim); err == nil {
		t.drop("w/" + Skeleton(c.Body.GetName()))
	}
	t.drop(queueKey(seq))
	t.queued--
}

// removed reports a name the operator took away that is not free again yet.
func (t *tx) removed(name string, now time.Time) bool {
	e := t.entry(name)
	return e != nil && e.Removed && now.Before(e.freeAt())
}

// waitingName is the name the claim at that place of the queue asks for, "" when there is none.
func (t *tx) waitingName(seq uint64) string {
	var w waiting
	if !t.read(queueKey(seq), &w) {
		return ""
	}
	c, err := OpenClaim(w.Claim)
	if err != nil {
		return ""
	}
	return c.Body.GetName()
}

// waitedFor reports a name another account waits for.
func (t *tx) waitedFor(name string, by keys.AKey) bool {
	var h held
	var w waiting
	if !t.read("w/"+Skeleton(name), &h) || !t.read(queueKey(h.Seq), &w) {
		return false
	}
	c, err := OpenClaim(w.Claim)
	return err == nil && !c.Account.Equal(by)
}

// drain takes waiting claims while the hourly bound allows, and drops those that waited a day. A
// store that fails leaves the queue for the next request.
func (s *Server) drain(now time.Time) {
	for {
		q, err := s.cfg.KV.Scan([]byte("q/"), 1)
		if err != nil || len(q) == 0 {
			return
		}
		var w waiting
		var c *Claim
		if json.Unmarshal(q[0].Value, &w) == nil {
			c, _ = OpenClaim(w.Claim)
		}
		expired := c == nil || now.Sub(time.Unix(int64(w.At), 0)) > queueLife
		if !expired && s.lastHour(now) >= s.cfg.QueueAfter {
			return
		}
		t := s.begin()
		if c != nil {
			t.unqueue(binary.BigEndian.Uint64(q[0].Key[2:]))
			a := t.account(c.Account)
			a.Waiting = 0
			// the operator may have reserved or removed the name while the claim waited
			if !expired && !t.reserved(c.Body.GetName()) && !t.removed(c.Body.GetName(), now) {
				t.take(c, w.Claim, &a, now)
				a.FromQueue = true
			}
			t.write(accountKey(c.Account), a)
			if t.err != nil && !expired {
				return
			}
		}
		if c == nil || t.err != nil { // a wish that cannot be applied any more
			t = s.begin()
			t.drop(string(q[0].Key))
			t.queued--
		}
		if t.commit() != nil {
			return
		}
	}
}

// take gives the account the name of its claim; the caller has checked that it may.
func (t *tx) take(c *Claim, raw []byte, a *account, now time.Time) {
	name := c.Body.GetName()
	since := uint64(now.Unix())
	if old := t.held(*a, c.Account, now); old != nil && old.Name != name && Skeleton(old.Name) != Skeleton(name) {
		t.release(old, now)
	}
	if e := t.entry(name); e != nil {
		if e.Name == name && c.Account.Equal(e.Account) {
			since = e.Since
		} else {
			t.drop("n/" + e.Name)
		}
	}
	if a.Held != "" && a.Held != name {
		a.Renamed = uint64(now.Unix())
	}
	a.Held = name
	t.put(&entry{Name: name, Account: c.Account, Claim: raw, Since: since, Issued: c.Body.GetIssued(), Findable: c.Body.GetFindable()})
	t.fresh = append(t.fresh, now)
}

func (s *Server) record(e *entry, now time.Time) []byte {
	if e == nil {
		return nil
	}
	raw, err := SealRecord(s.cfg.Key, e.Claim, e.Since, now)
	if err != nil {
		s.cfg.Log.Warn("names: signing a record", "err", err)
		return nil
	}
	return raw
}

// Claim applies a signed claim (names.md §3, §7). The puzzle is checked by the caller.
func (s *Server) Claim(raw []byte) Answer {
	c, err := OpenClaim(raw)
	if err != nil || c.Body.GetKind() != KindOfficial || !bytes.Equal(c.Body.GetServer(), s.cfg.Device[:]) {
		return Answer{Status: StatusInvalid}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	s.drain(now)
	t := s.begin()
	answer := s.claim(t, c, raw, now)
	if t.commit() != nil {
		return unavailable(now)
	}
	return answer
}

// unavailable is the answer of a server that cannot use its store: it says nothing about the name.
func unavailable(now time.Time) Answer {
	return Answer{Status: StatusRate, RetryAt: uint64(now.Add(time.Hour).Unix())}
}

// claim answers a claim and puts what it changes into t.
func (s *Server) claim(t *tx, c *Claim, raw []byte, now time.Time) Answer {
	a := t.account(c.Account)
	hash := sha256.Sum256(raw)
	name, issued := c.Body.GetName(), c.Body.GetIssued()
	retry := func(at time.Time) uint64 { return uint64(at.Unix()) }
	later := retry(now.Add(time.Hour))

	// the same claim again, with the queue: answered without the checks on issued
	if bytes.Equal(a.Last, hash[:]) {
		if a.Waiting != 0 {
			return Answer{Status: StatusQueued, RetryAt: later}
		}
		if a.FromQueue {
			if e := t.held(a, c.Account, now); e != nil && bytes.Equal(e.Claim, raw) {
				return Answer{Status: StatusOK, Record: s.record(e, now)}
			}
		}
	}
	if d := now.Sub(time.Unix(int64(issued), 0)); d > issuedSkew || d < -issuedSkew || issued <= a.Highest {
		return Answer{Status: StatusStale}
	}
	if !Valid(name) {
		return Answer{Status: StatusBadName}
	}
	reach := c.Body.GetReach()
	if reach != "" && (!c.Body.GetFindable() || !s.reachOK(reach, c.Account, now)) {
		return Answer{Status: StatusInvalid}
	}
	cur := t.held(a, c.Account, now)

	accept := func() {
		if a.Waiting != 0 {
			t.unqueue(a.Waiting)
			a.Waiting = 0
		}
		a.Highest, a.Last, a.FromQueue = issued, hash[:], false
	}
	if c.Body.GetRelease() {
		// the name released is the one held or the one waited for; both go
		waits := a.Waiting != 0 && t.waitingName(a.Waiting) == name
		if c.Body.GetFindable() || !waits && (cur == nil || cur.Name != name) {
			return Answer{Status: StatusInvalid}
		}
		accept()
		if cur != nil {
			t.release(cur, now)
		}
		t.write(accountKey(c.Account), a)
		return Answer{Status: StatusOK}
	}
	if cur != nil && cur.Name == name {
		// the bound is the account's own, so that nobody else's renewals hold it up; taking
		// oneself out of search is never held up at all
		if !cur.Findable || c.Body.GetFindable() {
			if until := time.Unix(int64(a.Since), 0).Add(time.Hour); !now.Before(until) {
				a.Since, a.Renewals = uint64(now.Unix()), 0
			} else if a.Renewals >= renewalsPerHour {
				return Answer{Status: StatusRate, RetryAt: retry(until)}
			}
			a.Renewals++
		}
		accept()
		cur.Claim, cur.Issued, cur.Findable = raw, issued, c.Body.GetFindable()
		t.put(cur)
		t.write(accountKey(c.Account), a)
		return Answer{Status: StatusOK, Record: s.record(cur, now)}
	}

	// a new name or a rename
	if t.reserved(name) {
		return Answer{Status: StatusReserved}
	}
	if e := t.entry(name); e != nil && (e.Removed || !c.Account.Equal(e.Account)) && now.Before(e.freeAt()) {
		return Answer{Status: StatusTaken}
	}
	if t.waitedFor(name, c.Account) {
		return Answer{Status: StatusTaken}
	}
	others := s.queueLen
	if a.Waiting != 0 {
		others--
	}
	if a.Held != "" && a.Held != name && a.Renamed != 0 {
		if at := time.Unix(int64(a.Renamed), 0).Add(renameEvery); now.Before(at) {
			return Answer{Status: StatusTooSoon, RetryAt: retry(at)}
		}
	}
	if others > 0 || s.lastHour(now) >= s.cfg.QueueAfter {
		if others >= s.cfg.QueueCap {
			return Answer{Status: StatusRate, RetryAt: later}
		}
		accept()
		s.lastSeq++
		a.Waiting = s.lastSeq
		t.write(queueKey(s.lastSeq), waiting{Claim: raw, At: uint64(now.Unix())})
		t.write("w/"+Skeleton(name), held{Seq: s.lastSeq})
		t.queued++
		t.write(accountKey(c.Account), a)
		return Answer{Status: StatusQueued, RetryAt: later}
	}
	accept()
	t.take(c, raw, &a, now)
	t.write(accountKey(c.Account), a)
	return Answer{Status: StatusOK, Record: s.record(t.entry(name), now)}
}

// busy applies the bound on lookups and searches.
func (s *Server) busy(now time.Time) (retryAt uint64, over bool) {
	if now.Unix() != s.second {
		s.second, s.asked = now.Unix(), 0
	}
	s.asked++
	return uint64(now.Unix() + 1), s.asked > s.cfg.PerSecond
}

// Lookup answers the record of a name whose holder is findable, and nothing for every other name.
func (s *Server) Lookup(name string) Answer {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	s.drain(now)
	if at, over := s.busy(now); over {
		return Answer{Status: StatusRate, RetryAt: at}
	}
	if !Valid(name) {
		return Answer{}
	}
	t := s.begin()
	e := t.entry(name)
	if t.commit() != nil {
		return unavailable(now)
	}
	if e == nil || e.Name != name || !e.Findable || !e.live(now) {
		return Answer{}
	}
	return Answer{Record: s.record(e, now)}
}

// Search answers at most 20 findable names that start with prefix, in alphabetic order.
func (s *Server) Search(prefix string) Found {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	s.drain(now)
	if at, over := s.busy(now); over {
		return Found{Status: StatusRate, RetryAt: at}
	}
	var f Found
	if len(prefix) < minPrefix || len(prefix) > maxName || !nameChars(prefix) {
		return f
	}
	key := []byte("n/" + prefix)
	var after []byte
	for range searchPages {
		page, err := s.cfg.KV.ScanFrom(key, after, searchPage)
		if err != nil {
			s.cfg.Log.Warn("names: searching", "err", err)
			a := unavailable(now)
			return Found{Status: a.Status, RetryAt: a.RetryAt}
		}
		for _, p := range page {
			after = p.Key
			name := string(p.Key[2:])
			t := s.begin()
			e := t.entry(name)
			if t.err != nil {
				_ = t.commit() // says what is wrong; the name is left out
				continue
			}
			if e == nil || e.Name != name || !e.Findable || !e.live(now) {
				t.drop("n/" + name) // expired since it was indexed
				_ = t.commit()
				continue
			}
			if len(f.Names) == maxFound {
				f.More = true
				return f
			}
			f.Names = append(f.Names, name)
		}
		if len(page) < searchPage {
			return f
		}
	}
	f.More = true
	return f
}

// Remove takes a name away by the operator's hand: nobody gets it for 90 days, the former holder
// included, and a signed removal record is kept. The account's claims stay remembered, so an old one
// cannot bring it back.
func (s *Server) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	t := s.begin()
	e := t.entry(name)
	if t.err == nil && (e == nil || e.Name != name || e.Removed || !now.Before(e.freeAt())) {
		return store.ErrNotFound
	}
	if t.err == nil {
		raw, err := SealRemoval(s.cfg.Key, name, now)
		if err != nil {
			return err
		}
		e.Removed = true
		t.release(e, now)
		t.pending["x/"+Skeleton(name)] = raw
	}
	return s.operator(t, "remove", name)
}

// Reserve keeps a name, and what looks like it, from being taken. Whoever holds it keeps it.
func (s *Server) Reserve(name string) error {
	if !Valid(name) {
		return ErrBadName
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.begin()
	t.write("r/"+Skeleton(name), name)
	return s.operator(t, "reserve", name)
}

// Unreserve takes back a Reserve. The names built into the server are not the operator's to free.
func (s *Server) Unreserve(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.begin()
	var kept string
	if !t.read("r/"+Skeleton(name), &kept) && t.err == nil {
		return store.ErrNotFound
	}
	t.drop("r/" + Skeleton(name))
	return s.operator(t, "unreserve", name)
}

// operator writes what the operator asked for and says so in the journal: names of lookups are never there.
func (s *Server) operator(t *tx, do, name string) error {
	err := t.commit()
	if err == nil {
		s.cfg.Log.Info("names: the operator", "do", do, "name", name)
	}
	return err
}
