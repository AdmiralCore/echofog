package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"google.golang.org/protobuf/proto"
)

// Reason is what the service tells a Reporter about a send.
type Reason int

const (
	// ReasonRefused: DELIVERED said refused or no session (the peer lost its state).
	ReasonRefused Reason = iota + 1
	// ReasonKeyMismatch: the handshake with the device failed on its key.
	ReasonKeyMismatch
	// ReasonStarted: a Start (a first message of a session) used the prekeys the directory gave.
	ReasonStarted
)

// Reporter is the optional second half of a Directory: the service reports what a send learned.
type Reporter interface {
	Report(account, device [32]byte, r Reason)
}

// BundleLink is the optional second half of a Link: one BUNDLE_GET to a device.
type BundleLink interface {
	Bundle(ctx context.Context, device [32]byte) ([]byte, error)
}

// SessionBundleLink is a BundleLink that can also ask over a session there already is, and calls nobody.
type SessionBundleLink interface {
	BundleOpen(ctx context.Context, device [32]byte) ([]byte, error)
}

// ErrNotAsked is a BUNDLE_GET that was never sent: no stream to the device could be opened.
var ErrNotAsked = errors.New("chat: the device was not asked")

// ErrKeyMismatch is a handshake with a device that failed because its key is not the one expected.
var ErrKeyMismatch = errors.New("chat: device key mismatch")

// Book is the card book KnownDir reads and feeds; *session.CardBook satisfies it.
type Book interface {
	DeviceList(node [32]byte) *objects.DeviceList
	AddDeviceList(dl *objects.DeviceList) error
	Add(c *objects.Card) (objects.AddResult, error)
	Latest(device [32]byte) *objects.Card
}

// KnownDirConfig configures a KnownDir.
type KnownDirConfig struct {
	DHT  Directory // nil: no DHT
	Book Book
	Link BundleLink // nil: no BUNDLE_GET
	// Live says whether a main session with the device is up.
	Live func(device [32]byte) bool
	// Direct says whether a direct connection may be opened for a send (not anonymous, no proxy, not relay-only,
	// not background-suspended). Nil means no.
	Direct func() bool
	// PrekeysHash returns the prekeys_hash of the newest unexpired card of the device (objects.md §3.1), or nil.
	PrekeysHash func(device [32]byte) []byte
	// Protected says an account is a contact (evicted last); nil: none.
	Protected func(node [32]byte) bool
	// MaxAccounts bounds the kept accounts; zero means 4096 (the card book's ceiling).
	MaxAccounts int
	KV          store.KV
	Now         func() time.Time
}

// Limits and pauses of the directory (chat-addressing.md).
const (
	// DefaultKnownAccounts is the default bound of the kept accounts.
	DefaultKnownAccounts = 4096
	// MaxKnownDevices bounds the kept devices of one account.
	MaxKnownDevices = 8
	// knownRefresh is how long a checked device list is trusted without asking the DHT again.
	knownRefresh = 6 * time.Hour
	// knownRetry is the pause between two tries of the DHT for one account after a failure.
	knownRetry = time.Minute
	// bundlePause is the pause between two BUNDLE_GETs to one device.
	bundlePause = 5 * time.Minute
	// persistEvery is how stale the persisted checked_at may be before it is rewritten.
	persistEvery = time.Hour
	knownVersion = 1
	knownRecord  = 'a'
	introRecord  = 'i'
	deviceRecord = 'v' // what one device of an account introduced itself with
)

type freshKey struct{}

// WithFreshStart marks a lookup made for a new Start: a prekeys object whose one-time prekey was used is not served.
func WithFreshStart(ctx context.Context) context.Context {
	return context.WithValue(ctx, freshKey{}, true)
}

// KnownDir is the directory of chat/2 and files/2: known data first, the device itself next, the DHT last
// (docs/protocol/v2/chat-addressing.md). Its mutex covers its own maps only: the book, the link, the DHT and the
// store are never called with it held.
type KnownDir struct {
	cfg    KnownDirConfig
	mu     sync.Mutex
	accs   map[[32]byte]*acct
	intros map[[32]byte]*introduced
	// byDevice is the introduction each device of an account gave of itself, by account and device. Only
	// the newest of an account is stored; the others are heard again.
	byDevice map[[32]byte]map[[32]byte]Introduction
	tick     uint64
	bg       sync.WaitGroup // background refreshes
}

// acct is what is kept for one account.
type acct struct {
	checked    time.Time              // the last successful check of the device list (local, not signed)
	persisted  time.Time              // checked as written to the store
	stale      bool                   // a send was refused: ask the DHT first, keep the rest as a fallback
	lastFail   time.Time              // the last failed DHT try
	refreshing bool                   // a background DHT refresh is running
	blocked    map[[32]byte]bool      // devices whose key did not match: no bundle is trusted until the DHT answers
	asked      map[[32]byte]time.Time // the last BUNDLE_GET to a device
	devs       map[[32]byte]*device
	touched    uint64
	written    []byte // the record as last written
}

type device struct {
	raw    []byte
	pk     *objects.Prekeys
	used   bool
	hasOPK bool
}

// record is the stored form: version byte, then JSON.
type record struct {
	CheckedAt int64       `json:"checked_at"`
	Devices   []deviceRec `json:"devices"`
}

type deviceRec struct {
	ID      []byte `json:"id"`
	Prekeys []byte `json:"prekeys"`
	Used    bool   `json:"used,omitempty"`
}

// NewKnownDir returns a KnownDir and restores what was kept: every object is verified again, an expired, damaged or
// unknown-version record is dropped.
func NewKnownDir(cfg KnownDirConfig) (*KnownDir, error) {
	if cfg.Book == nil || cfg.KV == nil {
		return nil, errors.New("chat: KnownDir needs a card book and a store")
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxAccounts <= 0 {
		cfg.MaxAccounts = DefaultKnownAccounts
	}
	d := &KnownDir{cfg: cfg, accs: map[[32]byte]*acct{}, intros: map[[32]byte]*introduced{}, byDevice: map[[32]byte]map[[32]byte]Introduction{}}
	if err := d.loadIntroductions(); err != nil {
		return nil, err
	}
	var es []store.Entry
	var last []byte
	for len(es) <= cfg.MaxAccounts { // pages: a scan has its own limit
		page, err := cfg.KV.ScanFrom([]byte{knownRecord}, last, 500)
		if err != nil {
			return nil, err
		}
		es = append(es, page...)
		if len(page) < 500 {
			break
		}
		last = page[len(page)-1].Key
	}
	now := cfg.Now()
	for _, e := range es {
		if len(e.Key) != 1+32 || len(e.Value) < 2 || e.Value[0] != knownVersion {
			continue
		}
		var id [32]byte
		copy(id[:], e.Key[1:])
		var r record
		if json.Unmarshal(e.Value[1:], &r) != nil {
			continue
		}
		a := &acct{devs: map[[32]byte]*device{}}
		if r.CheckedAt > 0 {
			a.checked = time.Unix(r.CheckedAt, 0)
			a.persisted = a.checked
		}
		for _, dr := range r.Devices {
			if len(dr.ID) != 32 || len(a.devs) >= MaxKnownDevices {
				continue
			}
			pk, err := objects.VerifyPrekeys(dr.Prekeys, now)
			if err != nil || !bytes.Equal(pk.DeviceID[:], dr.ID) {
				continue
			}
			a.devs[pk.DeviceID] = &device{raw: dr.Prekeys, pk: pk, used: dr.Used, hasOPK: len(pk.Body.GetOpks()) > 0}
		}
		if len(a.devs) == 0 && a.checked.IsZero() {
			continue
		}
		d.tick++
		a.touched = d.tick
		a.written = e.Value
		d.accs[id] = a
	}
	return d, nil
}

var errNoData = errors.New("chat: nothing is known about the account")

// listLive says a device list is usable now: one a device signed was accepted and stays so until another follows it,
// one no device signed holds while its term does.
func listLive(dl *objects.DeviceList, now time.Time) bool {
	if dl == nil {
		return false
	}
	if dl.By() != nil {
		return true
	}
	t := now.Unix()
	return t <= 0 || dl.Env.NotAfter > uint64(t) || uint64(t)-dl.Env.NotAfter < objects.ClockSkew
}

// Resolve implements Directory. Known data comes first and a refresh of it runs in the background, so a DHT that does not
// answer never delays a send; the DHT is asked in the call only when nothing known is usable.
func (d *KnownDir) Resolve(ctx context.Context, account [32]byte) (*dht.Resolved, error) {
	now := d.cfg.Now()
	fresh := ctx.Value(freshKey{}) != nil
	dl := d.cfg.Book.DeviceList(account)
	if !listLive(dl, now) {
		dl = nil
	}
	if dl != nil {
		if res := d.known(ctx, account, dl, fresh, now); res != nil {
			if d.refreshDue(account, dl, now) {
				d.refreshAsync(account, now)
			}
			return res, nil
		}
	}
	var dhtErr error = errNoData
	if d.claimDHT(account, now, false) {
		res, err := d.fromDHT(ctx, account, now)
		d.releaseDHT(account)
		if err == nil {
			return res, nil
		}
		dhtErr = err
	}
	return nil, dhtErr
}

// Known is Resolve without the DHT: what is kept about the account, or what its device hands over
// a session there is.
func (d *KnownDir) Known(ctx context.Context, account [32]byte) (*dht.Resolved, error) {
	now := d.cfg.Now()
	if dl := d.cfg.Book.DeviceList(account); listLive(dl, now) {
		if res := d.known(ctx, account, dl, false, now); res != nil {
			return res, nil
		}
	}
	return nil, errNoData
}

// dhtBackground bounds a refresh that runs without a caller.
const dhtBackground = 20 * time.Second

// refreshAsync asks the DHT in the background (one at a time per account, a minute apart after a failure).
func (d *KnownDir) refreshAsync(account [32]byte, now time.Time) {
	if !d.claimDHT(account, now, true) {
		return
	}
	d.bg.Add(1)
	go func() {
		defer d.bg.Done()
		defer d.releaseDHT(account)
		ctx, cancel := context.WithTimeout(context.Background(), dhtBackground)
		defer cancel()
		_, _ = d.fromDHT(ctx, account, now)
	}()
}

// wait blocks until the background refreshes have ended (tests).
func (d *KnownDir) wait() { d.bg.Wait() }

// refreshDue says the DHT should be asked: nothing was checked yet, a send was refused, or the last check is old.
func (d *KnownDir) refreshDue(account [32]byte, dl *objects.DeviceList, now time.Time) bool {
	if d.cfg.DHT == nil || dl == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.accs[account]
	if a == nil || a.checked.IsZero() || a.stale {
		return true
	}
	return now.Sub(a.checked) > knownRefresh
}

// claimDHT reserves a DHT try for the account: allowed when there is a DHT, none is running for it and the last one did not
// fail within a minute. A call that is not a refresh (nothing usable is known) does not wait for a running refresh.
func (d *KnownDir) claimDHT(account [32]byte, now time.Time, refresh bool) bool {
	if d.cfg.DHT == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.entryLocked(account)
	if refresh && a.refreshing {
		return false
	}
	if !a.lastFail.IsZero() && now.Sub(a.lastFail) < knownRetry {
		return false
	}
	if refresh {
		a.refreshing = true
	}
	return true
}

func (d *KnownDir) releaseDHT(account [32]byte) {
	d.mu.Lock()
	if a := d.accs[account]; a != nil {
		a.refreshing = false
	}
	d.mu.Unlock()
}

// entryLocked returns the record of an account, making an empty one. d.mu is held.
func (d *KnownDir) entryLocked(account [32]byte) *acct {
	a := d.accs[account]
	if a == nil {
		a = &acct{devs: map[[32]byte]*device{}}
		d.accs[account] = a
	}
	return a
}

func (d *KnownDir) fail(account [32]byte, now time.Time) {
	d.mu.Lock()
	d.entryLocked(account).lastFail = now
	d.mu.Unlock()
}

// candidates are the devices of a list in the order they are tried: a live session first, then the one added last.
func (d *KnownDir) candidates(dl *objects.DeviceList) [][32]byte {
	type cand struct {
		id    [32]byte
		live  bool
		added uint64
	}
	var cs []cand
	for _, dv := range dl.Devices() {
		k, err := keys.Parse(dv.GetKey())
		if err != nil || !dl.Contains(k) {
			continue
		}
		id := k.ID()
		live := d.cfg.Live != nil && d.cfg.Live(id)
		cs = append(cs, cand{id, live, dv.GetAdded()})
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].live != cs[j].live {
			return cs[i].live
		}
		if cs[i].added != cs[j].added {
			return cs[i].added > cs[j].added
		}
		return bytes.Compare(cs[i].id[:], cs[j].id[:]) < 0
	})
	out := make([][32]byte, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.id)
	}
	return out
}

// keptFor returns the verified, vouched prekeys kept for a device, dropping what no longer holds; and whether the account
// is marked stale.
func (d *KnownDir) keptFor(account, dev [32]byte, dl *objects.DeviceList, now time.Time) (*device, bool) {
	d.mu.Lock()
	a := d.accs[account]
	var cp *device
	var stale bool
	if a != nil {
		stale = a.stale
		if kd := a.devs[dev]; kd != nil && kd.pk != nil {
			c := *kd // a copy: the stored one is written under the lock by keep and Report
			cp = &c
		}
	}
	d.mu.Unlock()
	if cp == nil {
		return nil, stale
	}
	if _, err := objects.VerifyPrekeys(cp.raw, now); err != nil || !cp.pk.VouchedBy(dl) {
		d.dropDevice(account, dev)
		return nil, stale
	}
	return cp, stale
}

func (d *KnownDir) dropDevice(account, dev [32]byte) {
	d.mu.Lock()
	if a := d.accs[account]; a != nil {
		delete(a.devs, dev)
	}
	d.mu.Unlock()
	d.persist(account)
}

// known is steps 1 and 2: the kept prekeys of the first usable candidate, asking the device for a bundle when
// there are none or a fresh one is wanted.
func (d *KnownDir) known(ctx context.Context, account [32]byte, dl *objects.DeviceList, fresh bool, now time.Time) *dht.Resolved {
	for _, dev := range d.candidates(dl) {
		if only, ok := deviceOf(ctx); ok && dev != only {
			continue
		}
		kd, stale := d.keptFor(account, dev, dl, now)
		want := kd == nil || stale || (fresh && kd.used) || d.hashMismatch(dev, kd)
		if want {
			if pk := d.fetch(ctx, account, dev, dl, now); pk != nil {
				return d.resolved(dl, pk)
			}
		}
		if kd != nil {
			d.touch(account)
			return d.resolved(dl, kd.pk)
		}
	}
	return nil
}

// hashMismatch: the card of the device names other prekeys than the published ones kept here. A kept bundle (it carries a
// one-time prekey, so it is another object by design) is not compared.
func (d *KnownDir) hashMismatch(dev [32]byte, kd *device) bool {
	if d.cfg.PrekeysHash == nil || kd == nil || kd.hasOPK {
		return false
	}
	h := d.cfg.PrekeysHash(dev)
	if len(h) == 0 {
		return false
	}
	sum := sha256.Sum256(kd.raw)
	return !bytes.Equal(h, sum[:])
}

func (d *KnownDir) resolved(dl *objects.DeviceList, pk *objects.Prekeys) *dht.Resolved {
	res := &dht.Resolved{Devices: dl, Prekeys: []*objects.Prekeys{pk}}
	// the other devices of the account that keys are held of, after the chosen one: each gets its copy
	now := d.cfg.Now()
	for _, dev := range d.candidates(dl) {
		if dev == pk.DeviceID {
			continue
		}
		if kd, _ := d.keptFor(dl.NodeID, dev, dl, now); kd != nil {
			res.Prekeys = append(res.Prekeys, kd.pk)
		}
	}
	for _, dv := range dl.Devices() {
		if k, err := keys.Parse(dv.GetKey()); err == nil {
			if c := d.cfg.Book.Latest(k.ID()); c != nil {
				res.Cards = append(res.Cards, c)
			}
		}
	}
	return res
}

func (d *KnownDir) touch(account [32]byte) {
	d.mu.Lock()
	if a := d.accs[account]; a != nil {
		d.tick++
		a.touched = d.tick
	}
	d.mu.Unlock()
}

// fetch is step 2: one BUNDLE_GET to the device, over a new connection only where a direct one may be opened, else
// only over a session there is (it shows the device nothing new), at most once per device per bundlePause. The answer is verified and kept by the rules of §4; nil when there is none.
func (d *KnownDir) fetch(ctx context.Context, account, dev [32]byte, dl *objects.DeviceList, now time.Time) *objects.Prekeys {
	if d.cfg.Link == nil {
		return nil
	}
	ask, live := d.cfg.Link.Bundle, d.cfg.Live != nil && d.cfg.Live(dev)
	if d.cfg.Direct == nil || !d.cfg.Direct() {
		over, ok := d.cfg.Link.(SessionBundleLink)
		if !ok || !live {
			return nil
		}
		ask = over.BundleOpen
	} else if !live && d.cfg.Book.Latest(dev) == nil {
		return nil // nothing to reach the device by
	}
	d.mu.Lock()
	a := d.entryLocked(account)
	if a.blocked[dev] {
		d.mu.Unlock()
		return nil // a key mismatch: no bundle of this device until the DHT answers
	}
	if t, ok := a.asked[dev]; ok && now.Sub(t) < bundlePause {
		d.mu.Unlock()
		return nil
	}
	if a.asked == nil {
		a.asked = map[[32]byte]time.Time{}
	}
	a.asked[dev] = now
	d.mu.Unlock()

	raw, err := ask(ctx, dev)
	if err != nil {
		if errors.Is(err, ErrNotAsked) {
			// The request never reached the device: no pause. How often it is tried again is for
			// the outbox and the dial backoff.
			d.mu.Lock()
			delete(a.asked, dev)
			d.mu.Unlock()
		}
		return nil
	}
	pk, err := objects.VerifyPrekeys(raw, d.cfg.Now())
	if err != nil || pk.DeviceID != dev || !pk.VouchedBy(dl) {
		return nil
	}
	if !d.keep(account, pk, raw, false) {
		return nil
	}
	return pk
}

// SessionUp tells the directory that a session with the device came up: the pause between two
// BUNDLE_GETs to it ends, so a request that found no way to the device is repeated at once.
func (d *KnownDir) SessionUp(device [32]byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.accs {
		delete(a.asked, device)
	}
}

// keep stores prekeys by the rules of §4. A bundle (fromDHT false) never changes the identity key and never goes back; the
// DHT may re-key with a higher seq. It reports whether the object is the one kept.
func (d *KnownDir) keep(account [32]byte, pk *objects.Prekeys, raw []byte, fromDHT bool) bool {
	d.mu.Lock()
	a := d.entryLocked(account)
	kd := a.devs[pk.DeviceID]
	if kd != nil && kd.pk != nil {
		sameIK := bytes.Equal(kd.pk.Body.GetIk(), pk.Body.GetIk())
		switch {
		case !sameIK && !fromDHT:
			d.mu.Unlock()
			return false
		case pk.Env.Seq < kd.pk.Env.Seq:
			d.mu.Unlock()
			return false
		case fromDHT && sameIK && pk.Env.Seq == kd.pk.Env.Seq:
			d.mu.Unlock()
			return true // what is kept is as new; a bundle with its one-time prekey stays
		}
	}
	if kd == nil {
		if len(a.devs) >= MaxKnownDevices {
			d.mu.Unlock()
			return false
		}
		kd = &device{}
		a.devs[pk.DeviceID] = kd
	}
	kd.raw, kd.pk, kd.used, kd.hasOPK = raw, pk, false, len(pk.Body.GetOpks()) > 0
	d.tick++
	a.touched = d.tick
	d.mu.Unlock()
	d.persist(account)
	return true
}

// fromDHT is step 3: ask the DHT, merge the answer by the no-rollback rules, feed the book.
func (d *KnownDir) fromDHT(ctx context.Context, account [32]byte, now time.Time) (*dht.Resolved, error) {
	res, err := d.cfg.DHT.Resolve(ctx, account)
	if err == nil && (res == nil || res.Devices == nil || res.Devices.NodeID != account) {
		err = errNoData
	}
	if err != nil {
		d.fail(account, now)
		return nil, err
	}
	dl := d.cfg.Book.DeviceList(account)
	if !listLive(dl, now) || res.Devices.Newer(dl) {
		_ = d.cfg.Book.AddDeviceList(res.Devices)
		if dl = d.cfg.Book.DeviceList(account); dl == nil { // refused: nothing is taken from it
			d.fail(account, now)
			return nil, errNoData
		}
	}
	for _, c := range res.Cards {
		if c != nil {
			_, _ = d.cfg.Book.Add(c)
		}
	}
	for _, p := range res.Prekeys {
		if p != nil && p.VouchedBy(dl) {
			d.keep(account, p, p.Env.Raw, true)
		}
	}
	d.mu.Lock()
	a := d.entryLocked(account)
	a.checked, a.stale, a.lastFail, a.blocked = now, false, time.Time{}, nil // the DHT has spoken: a re-key is allowed
	d.mu.Unlock()
	d.persist(account)

	out := &dht.Resolved{Devices: dl}
	for _, c := range res.Cards {
		if c != nil && dl.Contains(c.DeviceKey) {
			out.Cards = append(out.Cards, c)
		}
	}
	for _, dev := range d.candidates(dl) {
		if only, ok := deviceOf(ctx); ok && dev != only {
			continue
		}
		if kd, _ := d.keptFor(account, dev, dl, now); kd != nil {
			out.Prekeys = append(out.Prekeys, kd.pk)
		}
	}
	if len(out.Prekeys) == 0 {
		return nil, errNoData
	}
	return out, nil
}

// Report implements Reporter.
func (d *KnownDir) Report(account, dev [32]byte, r Reason) {
	d.mu.Lock()
	a := d.accs[account]
	if a == nil {
		d.mu.Unlock()
		return
	}
	changed := false
	switch r {
	case ReasonRefused:
		a.stale = true
	case ReasonKeyMismatch:
		a.stale = true
		if a.blocked == nil {
			a.blocked = map[[32]byte]bool{}
		}
		a.blocked[dev] = true
		if _, ok := a.devs[dev]; ok {
			delete(a.devs, dev)
			changed = true
		}
	case ReasonStarted:
		if kd := a.devs[dev]; kd != nil && !kd.used {
			kd.used = true
			changed = true
		}
	}
	d.mu.Unlock()
	if changed {
		d.persist(account)
	}
}

// persist writes the record of an account when something that is stored changed (the checked time only when the
// stored one is an hour old), and applies the bound.
func (d *KnownDir) persist(account [32]byte) {
	d.mu.Lock()
	a := d.accs[account]
	if a == nil {
		d.mu.Unlock()
		return
	}
	checked := a.persisted
	if a.checked.Sub(a.persisted) > persistEvery {
		checked = a.checked
	}
	r := record{}
	if !checked.IsZero() {
		r.CheckedAt = checked.Unix()
	}
	ids := make([][32]byte, 0, len(a.devs))
	for id, kd := range a.devs {
		if kd.pk != nil {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return bytes.Compare(ids[i][:], ids[j][:]) < 0 })
	for _, id := range ids {
		kd := a.devs[id]
		r.Devices = append(r.Devices, deviceRec{ID: id[:], Prekeys: kd.raw, Used: kd.used})
	}
	body, err := json.Marshal(r)
	if err != nil {
		d.mu.Unlock()
		return
	}
	val := append([]byte{knownVersion}, body...)
	if bytes.Equal(val, a.written) {
		d.mu.Unlock()
		return
	}
	a.written = val
	a.persisted = checked
	evict := d.evictLocked(account)
	d.mu.Unlock()
	key := append([]byte{knownRecord}, account[:]...)
	_ = d.cfg.KV.Put(key, val)
	for _, id := range evict {
		_ = d.cfg.KV.Delete(append([]byte{knownRecord}, id[:]...))
	}
}

// evictLocked brings the accounts down to the bound: accounts that are not contacts go first, the longest unused first;
// contacts only when nothing else is left (the policy of the card book, session/cards_cap.go). keep is never evicted.
func (d *KnownDir) evictLocked(keep [32]byte) [][32]byte {
	var out [][32]byte
	for len(d.accs) > d.cfg.MaxAccounts {
		var victim [32]byte
		var vt uint64
		var vProtected, found bool
		for id, a := range d.accs {
			if id == keep {
				continue
			}
			p := d.cfg.Protected != nil && d.cfg.Protected(id)
			if !found || (vProtected && !p) || (p == vProtected && a.touched < vt) {
				victim, vt, vProtected, found = id, a.touched, p, true
			}
		}
		if !found {
			break
		}
		delete(d.accs, victim)
		out = append(out, victim)
	}
	return out
}

// Bundle is one BUNDLE_GET to a device over a chat/2 stream: the answer is a prekeys/2 object (not verified here).
func (l *StreamLink) Bundle(ctx context.Context, device [32]byte) ([]byte, error) {
	return l.bundle(ctx, l.Open, device)
}

// BundleOpen is Bundle over a session there already is (SessionBundleLink).
func (l *StreamLink) BundleOpen(ctx context.Context, device [32]byte) ([]byte, error) {
	if l.OpenExisting == nil {
		return nil, fmt.Errorf("%w: %w", ErrNotAsked, ErrNotConnected)
	}
	return l.bundle(ctx, l.OpenExisting, device)
}

func (l *StreamLink) bundle(ctx context.Context, open func(context.Context, [32]byte) (Stream, error), device [32]byte) ([]byte, error) {
	st, err := open(ctx, device)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotAsked, err)
	}
	req := l.req.Add(1)
	body, err := objects.Marshal(&chatpb.BundleGet{Req: req})
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	if err := st.WriteFrame(FrameBundleGet, 0, body); err != nil {
		_ = st.Close()
		return nil, err
	}
	type answer struct {
		raw []byte
		err error
	}
	got := make(chan answer, 1)
	go func() {
		for {
			f, err := st.ReadFrame()
			if err != nil {
				got <- answer{err: ErrNoAnswer}
				return
			}
			if f.Ignorable() {
				continue
			}
			if f.Type != FrameBundle {
				got <- answer{err: ErrNoAnswer}
				return
			}
			b, err := chatpb.ParseBundle(f.Payload)
			if err != nil {
				got <- answer{err: ErrNoAnswer}
				return
			}
			if b.Req != req {
				continue
			}
			got <- answer{raw: b.Prekeys}
			return
		}
	}()
	after := l.After
	if after == nil {
		after = time.After
	}
	select {
	case a := <-got:
		if a.err != nil {
			_ = st.CloseWithCode(frame.CodeProtocolViolation, "")
			return nil, a.err
		}
		_ = st.Close()
		return a.raw, nil
	case <-after(BundleGetTimeout):
		_ = st.CloseWithCode(frame.CodeTimeout, "")
		return nil, ErrNoAnswer
	case <-ctx.Done():
		_ = st.CloseWithCode(frame.CodeTimeout, "")
		return nil, ctx.Err()
	}
}

// Introduction is what an account said of itself in an intro (services.md §4.2.1), after its objects
// were checked.
type Introduction struct {
	Anchors  []objects.Anchor
	Seq      uint64
	Private  *chatpb.QueueRef
	Recovery *chatpb.QueueRef
	Meet     []byte
	until    time.Time // the end of the anchors object
	// Hash names the version of the card (chatpb.CardHash).
	Hash []byte
}

const (
	// maxUnverified bounds the introductions kept of accounts that are not contacts.
	maxUnverified = 200
	// unverifiedLife is how long one of them is kept.
	unverifiedLife = 14 * 24 * time.Hour
)

// ErrBadIntro is an intro whose objects do not hold for the account that sent it.
var ErrBadIntro = errors.New("chat: the introduction does not hold")

// introKeeper is a Directory that says what it keeps of introductions.
type introKeeper interface {
	Introduced(account [32]byte) (Introduction, bool)
}

// Introducer is the optional part of a Directory that takes introductions.
type Introducer interface {
	Offer(account [32]byte, in *chatpb.Intro) error
}

// OfferKeys takes of an introduction what its account signed, so that the letter that carries it can
// be opened: the device list and the prekeys. The queues and the meeting secret are signed by nobody
// and are taken with Offer only, once a letter of the account has opened.
func (d *KnownDir) OfferKeys(account [32]byte, in *chatpb.Intro) error {
	return d.offer(account, in, false)
}

// Offer takes the introduction an account sent: every object is checked against that account before
// anything is kept, then the keys go the way of a bundle (keep). An intro with older anchors than the
// ones kept changes nothing and is no fault: letters overtake each other. ErrBadIntro is final, any
// other error is the store.
// The signed list and the keys of a device are taken even when the addresses are older than the kept ones.
func (d *KnownDir) Offer(account [32]byte, in *chatpb.Intro) error {
	return d.offer(account, in, true)
}

func (d *KnownDir) offer(account [32]byte, in *chatpb.Intro, addresses bool) error {
	now := d.cfg.Now()
	dl, err := objects.VerifyCarriedDeviceList(in.GetDevices(), now)
	if err != nil || dl.NodeID != account {
		return fmt.Errorf("%w: device list", ErrBadIntro)
	}
	pk, err := objects.VerifyPrekeys(in.GetPrekeys(), now)
	if err != nil || !pk.VouchedBy(dl) {
		return fmt.Errorf("%w: prekeys", ErrBadIntro)
	}
	got, err := introduction(in, account, now)
	if err != nil {
		return err
	}
	// newest says that this is not older than what the device has said before: only that goes to disk
	old, ok := d.Introduced(account)
	// a link names a queue its maker chose: it moves no device of an account that has spoken itself
	newest := addresses && !(ok && got.Recovery == nil && old.Recovery != nil) && d.noteDevice(account, pk.DeviceID, got)
	// the signed list counts by its own order, whatever is said of addresses: a removal must not be lost because
	// another device of the account spoke later
	_ = d.cfg.Book.AddDeviceList(dl) // an older or a conflicting list: the kept one decides
	if ok && (got.Seq < old.Seq || got.Recovery == nil && old.Recovery != nil) {
		// an older introduction may be that of another device of the account, whose keys are not held yet
		if kept := d.cfg.Book.DeviceList(account); kept != nil && pk.VouchedBy(kept) {
			if kd, _ := d.keptFor(account, pk.DeviceID, kept, now); kd == nil {
				d.keep(account, pk, in.GetPrekeys(), false)
			}
			if newest {
				d.saveDevice(account, pk.DeviceID, in, now)
			}
		}
		return nil // older, or a link where the account itself has spoken
	}
	if kept := d.cfg.Book.DeviceList(account); kept == nil || !pk.VouchedBy(kept) {
		return fmt.Errorf("%w: the device is not listed", ErrBadIntro)
	}
	if !d.keep(account, pk, in.GetPrekeys(), false) {
		return fmt.Errorf("%w: prekeys older than the kept ones, or another identity key", ErrBadIntro)
	}
	if newest {
		d.saveDevice(account, pk.DeviceID, in, now)
	}
	if !addresses {
		if ok {
			return nil // what is kept stays until a letter opens
		}
		// kept without addresses, so that it counts in the budget of the unverified
		in = &chatpb.Intro{Devices: in.GetDevices(), Prekeys: in.GetPrekeys(), Anchors: in.GetAnchors()}
		got.Private, got.Recovery, got.Meet = nil, nil, nil
	}
	raw, err := objects.Marshal(in)
	if err != nil {
		return err
	}
	val, err := json.Marshal(introRec{At: now.UnixNano(), Intro: raw})
	if err != nil {
		return err
	}
	if err := d.cfg.KV.Put(introKey(account), append([]byte{knownVersion}, val...)); err != nil {
		return err
	}
	d.mu.Lock()
	d.intros[account] = &introduced{at: now, got: got}
	d.mu.Unlock()
	d.trimIntroductions(account)
	return nil
}

// OfferLink takes the intro of a link of account that was opened here: until the account introduces
// itself, letters go into the queue of the link.
func (d *KnownDir) OfferLink(account [32]byte, in *chatpb.LinkIntro) error {
	return d.Offer(account, &chatpb.Intro{Devices: in.GetDevices(), Prekeys: in.GetPrekeys(), Anchors: in.GetAnchors(), Private: in.GetQueue()})
}

// introduction checks the address part of an intro of account.
func introduction(in *chatpb.Intro, account [32]byte, now time.Time) (Introduction, error) {
	an, err := objects.VerifyAnchors(in.GetAnchors(), now, 0)
	if err != nil || an.NodeID != account {
		return Introduction{}, fmt.Errorf("%w: anchors", ErrBadIntro)
	}
	for _, q := range []*chatpb.QueueRef{in.GetPrivate(), in.GetRecovery()} {
		if q == nil && in.GetRecovery() == nil {
			continue // the intro of a link has one queue; one kept before its letter opened has none
		}
		if !slices.ContainsFunc(an.List, func(a objects.Anchor) bool { return bytes.Equal(a.Node[:], q.GetAnchor()) }) {
			return Introduction{}, fmt.Errorf("%w: a queue on a relay that is not an anchor", ErrBadIntro)
		}
	}
	return Introduction{Anchors: an.List, Seq: an.Seq, Private: in.GetPrivate(), Recovery: in.GetRecovery(),
		Meet: slices.Clone(in.GetMeetSecret()), until: time.Unix(int64(an.NotAfter), 0), Hash: chatpb.CardHash(in.GetDevices(), in.GetAnchors())}, nil
}

type introduced struct {
	at  time.Time
	got Introduction
}

type introRec struct {
	At    int64  `json:"at"`
	Intro []byte `json:"intro"`
}

func introKey(account [32]byte) []byte { return append([]byte{introRecord}, account[:]...) }

// Introduced is the introduction kept of an account, while its anchors last.
func (d *KnownDir) Introduced(account [32]byte) (Introduction, bool) {
	protected := d.cfg.Protected != nil && d.cfg.Protected(account)
	now := d.cfg.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.intros[account]
	if i == nil || !now.Before(i.got.until) || (!protected && now.Sub(i.at) > unverifiedLife) {
		return Introduction{}, false
	}
	return i.got, true
}

// IntroducedAccounts names the accounts an introduction is kept of.
func (d *KnownDir) IntroducedAccounts() [][32]byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([][32]byte, 0, len(d.intros))
	for id := range d.intros {
		out = append(out, id)
	}
	return out
}

// IntroductionBytes is the introduction of an account as it is kept, or nil: what another device of this account
// needs to write to it (sync.md, "contacts").
func (d *KnownDir) IntroductionBytes(account [32]byte) []byte {
	v, err := d.cfg.KV.Get(introKey(account))
	var r introRec
	if err != nil || len(v) < 2 || v[0] != knownVersion || json.Unmarshal(v[1:], &r) != nil {
		return nil
	}
	return r.Intro
}

// trimIntroductions drops the introductions of accounts that are not contacts: those older than
// unverifiedLife, and the oldest above maxUnverified. What the directory kept of them goes too. keep
// is never dropped.
func (d *KnownDir) trimIntroductions(keep [32]byte) {
	now := d.cfg.Now()
	d.mu.Lock()
	all := make(map[[32]byte]time.Time, len(d.intros))
	for id, i := range d.intros {
		all[id] = i.at
	}
	d.mu.Unlock()
	var loose, drop [][32]byte
	for id, at := range all {
		switch {
		case id == keep || d.cfg.Protected != nil && d.cfg.Protected(id):
		case now.Sub(at) > unverifiedLife:
			drop = append(drop, id)
		default:
			loose = append(loose, id)
		}
	}
	room := maxUnverified
	if d.cfg.Protected == nil || !d.cfg.Protected(keep) {
		room--
	}
	if over := len(loose) - room; over > 0 {
		slices.SortFunc(loose, func(a, b [32]byte) int { return all[a].Compare(all[b]) })
		drop = append(drop, loose[:over]...)
	}
	var devices [][]byte
	d.mu.Lock()
	for _, id := range drop {
		for dev := range d.byDevice[id] {
			devices = append(devices, deviceRecordKey(id, dev))
		}
		delete(d.intros, id)
		delete(d.byDevice, id)
		delete(d.accs, id)
	}
	d.mu.Unlock()
	for _, id := range drop {
		_ = d.cfg.KV.Delete(introKey(id))
		_ = d.cfg.KV.Delete(append([]byte{knownRecord}, id[:]...))
	}
	for _, key := range devices {
		_ = d.cfg.KV.Delete(key)
	}
}

func deviceRecordKey(account, device [32]byte) []byte {
	return append(append([]byte{deviceRecord}, account[:]...), device[:]...)
}

// saveDevice keeps what a device introduced itself with, so that after a restart a letter for it does
// not wait until it says so again.
func (d *KnownDir) saveDevice(account, device [32]byte, in *chatpb.Intro, now time.Time) {
	if in.GetPrivate() == nil {
		return
	}
	raw, err := objects.Marshal(in)
	if err != nil {
		return
	}
	val, err := json.Marshal(introRec{At: now.UnixNano(), Intro: raw})
	if err != nil {
		return
	}
	_ = d.cfg.KV.Put(deviceRecordKey(account, device), append([]byte{knownVersion}, val...))
}

// loadDevices restores what the devices of the introduced accounts said; the rest is removed.
func (d *KnownDir) loadDevices() error {
	var last []byte
	for {
		page, err := d.cfg.KV.ScanFrom([]byte{deviceRecord}, last, 500)
		if err != nil {
			return err
		}
		for _, e := range page {
			var r introRec
			in := &chatpb.Intro{}
			if len(e.Key) != 1+64 {
				continue
			}
			account, device := [32]byte(e.Key[1:33]), [32]byte(e.Key[33:])
			if d.intros[account] == nil || len(e.Value) < 2 || e.Value[0] != knownVersion ||
				json.Unmarshal(e.Value[1:], &r) != nil || proto.Unmarshal(r.Intro, in) != nil {
				_ = d.cfg.KV.Delete(e.Key)
				continue
			}
			got, err := introduction(in, account, d.cfg.Now())
			if err != nil {
				_ = d.cfg.KV.Delete(e.Key)
				continue
			}
			d.noteDevice(account, device, got)
		}
		if len(page) < 500 {
			return nil
		}
		last = page[len(page)-1].Key
	}
}

// loadIntroductions restores the kept introductions; what no longer verifies is left out.
func (d *KnownDir) loadIntroductions() error {
	var last []byte
	for {
		page, err := d.cfg.KV.ScanFrom([]byte{introRecord}, last, 500)
		if err != nil {
			return err
		}
		for _, e := range page {
			var r introRec
			in := &chatpb.Intro{}
			if len(e.Key) != 1+32 || len(e.Value) < 2 || e.Value[0] != knownVersion || json.Unmarshal(e.Value[1:], &r) != nil ||
				proto.Unmarshal(r.Intro, in) != nil {
				continue
			}
			var id [32]byte
			copy(id[:], e.Key[1:])
			got, err := introduction(in, id, d.cfg.Now())
			if err != nil {
				continue
			}
			d.intros[id] = &introduced{at: time.Unix(0, r.At), got: got}
			if pk, err := objects.VerifyPrekeys(in.GetPrekeys(), d.cfg.Now()); err == nil {
				d.noteDevice(id, pk.DeviceID, got)
			}
		}
		if len(page) < 500 {
			return d.loadDevices()
		}
		last = page[len(page)-1].Key
	}
}

// IntroducedBy is the introduction a device of an account gave of itself (MULTIDEVICE-4).
func (d *KnownDir) IntroducedBy(account, device [32]byte) (Introduction, bool) {
	now := d.cfg.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	got, ok := d.byDevice[account][device]
	if !ok || got.Private == nil || !now.Before(got.until) {
		return Introduction{}, false
	}
	return got, true
}

// noteDevice remembers what a device introduced itself with, unless something newer of it is held,
// and says whether it did.
func (d *KnownDir) noteDevice(account, device [32]byte, got Introduction) bool {
	if got.Private == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	m := d.byDevice[account]
	if m == nil {
		if len(d.byDevice) >= maxUnverified+len(d.intros) {
			return false
		}
		m = map[[32]byte]Introduction{}
		d.byDevice[account] = m
	}
	if old, ok := m[device]; ok && got.Seq < old.Seq || !ok && len(m) >= MaxKnownDevices {
		return false
	}
	m[device] = got
	return true
}
