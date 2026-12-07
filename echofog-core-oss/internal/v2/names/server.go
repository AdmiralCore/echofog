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

// Server is the directory of one primary name server.
type Server struct {
	cfg Config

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
	s := &Server{cfg: cfg}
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

// read and write keep the records as JSON; a store that fails is a server that does not answer, so
// the errors only reach the journal.
func (s *Server) read(key string, v any) bool {
	b, err := s.cfg.KV.Get([]byte(key))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.cfg.Log.Warn("names: reading the store", "err", err)
		}
		return false
	}
	return json.Unmarshal(b, v) == nil
}

func (s *Server) write(key string, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		err = s.cfg.KV.Put([]byte(key), b)
	}
	if err != nil {
		s.cfg.Log.Warn("names: writing the store", "err", err)
	}
}

func (s *Server) drop(key string) {
	if err := s.cfg.KV.Delete([]byte(key)); err != nil {
		s.cfg.Log.Warn("names: writing the store", "err", err)
	}
}

func accountKey(k keys.AKey) string {
	id := k.ID()
	return "a/" + string(id[:])
}

func queueKey(seq uint64) string { return string(binary.BigEndian.AppendUint64([]byte("q/"), seq)) }

func (s *Server) account(k keys.AKey) account {
	var a account
	s.read(accountKey(k), &a)
	return a
}

func (s *Server) entry(name string) *entry {
	e := &entry{}
	if !s.read("s/"+Skeleton(name), e) {
		return nil
	}
	return e
}

// held is the name the account holds now, nil when none.
func (s *Server) held(a account, k keys.AKey, now time.Time) *entry {
	if a.Held == "" {
		return nil
	}
	e := s.entry(a.Held)
	if e == nil || e.Name != a.Held || !k.Equal(e.Account) || !e.live(now) {
		return nil
	}
	return e
}

func (s *Server) put(e *entry) {
	s.write("s/"+Skeleton(e.Name), e)
	if e.Findable && e.Released == 0 {
		s.write("n/"+e.Name, struct{}{})
	} else {
		s.drop("n/" + e.Name)
	}
}

func (s *Server) release(e *entry, now time.Time) {
	e.Released, e.Claim, e.Findable = uint64(now.Unix()), nil, false
	s.put(e)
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
	a := s.account(c.Account)
	hash := sha256.Sum256(raw)
	if e := s.held(a, c.Account, s.cfg.Now()); e != nil && e.Name == c.Body.GetName() || bytes.Equal(a.Last, hash[:]) {
		return min(renewalBits, full)
	}
	return full
}

// unqueue removes a waiting claim and the hold on its name.
func (s *Server) unqueue(seq uint64) {
	var w waiting
	if !s.read(queueKey(seq), &w) {
		return
	}
	if c, err := OpenClaim(w.Claim); err == nil {
		s.drop("w/" + Skeleton(c.Body.GetName()))
	}
	s.drop(queueKey(seq))
	s.queueLen--
}

// waitedFor reports a name another account waits for.
func (s *Server) waitedFor(name string, by keys.AKey) bool {
	var h held
	var w waiting
	if !s.read("w/"+Skeleton(name), &h) || !s.read(queueKey(h.Seq), &w) {
		return false
	}
	c, err := OpenClaim(w.Claim)
	return err == nil && !c.Account.Equal(by)
}

// drain takes waiting claims while the hourly bound allows, and drops those that waited a day.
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
		if c == nil {
			s.drop(string(q[0].Key))
			s.queueLen--
			continue
		}
		s.unqueue(binary.BigEndian.Uint64(q[0].Key[2:]))
		a := s.account(c.Account)
		a.Waiting = 0
		if !expired {
			s.take(c, w.Claim, &a, now)
			a.FromQueue = true
		}
		s.write(accountKey(c.Account), a)
	}
}

// take gives the account the name of its claim; the caller has checked that it may.
func (s *Server) take(c *Claim, raw []byte, a *account, now time.Time) {
	name := c.Body.GetName()
	since := uint64(now.Unix())
	if old := s.held(*a, c.Account, now); old != nil && old.Name != name && Skeleton(old.Name) != Skeleton(name) {
		s.release(old, now)
	}
	if e := s.entry(name); e != nil {
		if e.Name == name && c.Account.Equal(e.Account) {
			since = e.Since
		} else {
			s.drop("n/" + e.Name)
		}
	}
	if a.Held != "" && a.Held != name {
		a.Renamed = uint64(now.Unix())
	}
	a.Held = name
	s.put(&entry{Name: name, Account: c.Account, Claim: raw, Since: since, Issued: c.Body.GetIssued(), Findable: c.Body.GetFindable()})
	s.fresh = append(s.fresh, now)
}

func (s *Server) record(e *entry, now time.Time) []byte {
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
	a := s.account(c.Account)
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
			if e := s.held(a, c.Account, now); e != nil && bytes.Equal(e.Claim, raw) {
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
	cur := s.held(a, c.Account, now)

	accept := func() {
		if a.Waiting != 0 {
			s.unqueue(a.Waiting)
			a.Waiting = 0
		}
		a.Highest, a.Last, a.FromQueue = issued, hash[:], false
	}
	if c.Body.GetRelease() {
		if cur == nil || cur.Name != name || c.Body.GetFindable() {
			return Answer{Status: StatusInvalid}
		}
		accept()
		s.release(cur, now)
		s.write(accountKey(c.Account), a)
		return Answer{Status: StatusOK}
	}
	if cur != nil && cur.Name == name {
		accept()
		cur.Claim, cur.Issued, cur.Findable = raw, issued, c.Body.GetFindable()
		s.put(cur)
		s.write(accountKey(c.Account), a)
		return Answer{Status: StatusOK, Record: s.record(cur, now)}
	}

	// a new name or a rename
	if Reserved(name, s.cfg.Reserved) {
		return Answer{Status: StatusReserved}
	}
	if e := s.entry(name); e != nil && !c.Account.Equal(e.Account) && now.Before(e.freeAt()) {
		return Answer{Status: StatusTaken}
	}
	if s.waitedFor(name, c.Account) {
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
		s.write(queueKey(s.lastSeq), waiting{Claim: raw, At: uint64(now.Unix())})
		s.write("w/"+Skeleton(name), held{Seq: s.lastSeq})
		s.queueLen++
		s.write(accountKey(c.Account), a)
		return Answer{Status: StatusQueued, RetryAt: later}
	}
	accept()
	s.take(c, raw, &a, now)
	s.write(accountKey(c.Account), a)
	return Answer{Status: StatusOK, Record: s.record(s.entry(name), now)}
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
	e := s.entry(name)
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
			return f
		}
		for _, p := range page {
			after = p.Key
			name := string(p.Key[2:])
			if e := s.entry(name); e == nil || e.Name != name || !e.Findable || !e.live(now) {
				s.drop("n/" + name) // expired since it was indexed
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

// Remove takes a name away by the operator's hand. The account's claims stay remembered, so an old
// one cannot bring it back.
func (s *Server) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now()
	e := s.entry(name)
	if e == nil || e.Name != name || e.Released != 0 {
		return store.ErrNotFound
	}
	s.release(e, now)
	return nil
}
