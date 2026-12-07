package noise3

import (
	"encoding/hex"
	"log/slog"
	mrand "math/rand/v2"
	"sync"
	"time"
)

// KV is the persistent key-value surface the replay cache needs. It is the same shape as
// store.KV narrowed to three methods, so node.Host.Store("noise3") satisfies it without this
// package importing the store.
type KV interface {
	Has(key []byte) (bool, error)
	Get(key []byte) ([]byte, error)
	PutTTL(key, value []byte, ttl time.Duration) error
}

// Replay cache of wire.md §2.5 step 5: selectors are kept for 900 s. The filter is aging: the
// bloomSet rotates generations on the injected clock, so capacity is reclaimed and the false
// positive rate stays bounded (see budget.go). It is flushed to KV at least every uniform(8,12) s,
// including from the listener sweep timer, so a restart does not reopen the replay window.
const (
	replayTTL      = bloomGens * bloomPeriod
	replayFlushMin = 8 * time.Second
	replayFlushMax = 12 * time.Second
)

type replayCache struct {
	mu        sync.Mutex
	set       *bloomSet
	kv        KV
	nextFlush time.Time
	rnd       *mrand.Rand
	// persisting is true while a KV write is in flight and mu is released. A flush that arrives
	// in that window is folded into the write in flight via again, so two writers never race on
	// the same generation.
	persisting bool
	again      bool
	// prefix goes before the names of the stored parts: the filters of several masking keys share a store.
	prefix string
	// since is when a shared filter came into being in this process; zero for a private one. An Init
	// stamped before it is refused: the stored filter may miss what was taken just before a restart.
	since int64
	// writeDone wakes a blocking flush once the write in flight has finished.
	writeDone *sync.Cond
	// onError receives persistence errors; nil logs them. A failed write keeps the generation
	// dirty so the next flush retries it and a restart does not reopen the replay window.
	onError func(error)
}

func newReplayCache(kv KV, now time.Time, rnd *mrand.Rand) *replayCache {
	return openReplayCache(kv, "", now, rnd)
}

// The filter of a masking key that is kept (it has a store) is one for all listeners of the process that take
// Inits for that key: the answers of a flow are keyed by the Init and the masking key alone, so an Init taken
// twice, on whatever address, makes two flows that seal with the same keys from packet number 0.
var shared = struct {
	sync.Mutex
	m map[[32]byte]*sharedReplay
}{m: map[[32]byte]*sharedReplay{}}

type sharedReplay struct {
	cache *replayCache
	users int
}

// acquireReplay returns the filter for the masking key with this public value. Without a store the key lives no
// longer than its listener (a hole punch draws a fresh one), and the filter is the listener's own.
func acquireReplay(public [32]byte, kv KV, now time.Time) *replayCache {
	if kv == nil {
		return newReplayCache(nil, now, nil)
	}
	shared.Lock()
	defer shared.Unlock()
	s := shared.m[public]
	if s == nil {
		c := openReplayCache(kv, "k"+hex.EncodeToString(public[:8])+"/", now, nil)
		c.since = now.Unix()
		s = &sharedReplay{cache: c}
		shared.m[public] = s
	}
	s.users++
	return s.cache
}

// releaseReplay writes the filter out and forgets it when nobody uses it any more.
func releaseReplay(public [32]byte, c *replayCache, now time.Time) {
	c.flush(now)
	shared.Lock()
	defer shared.Unlock()
	if s := shared.m[public]; s != nil && s.cache == c {
		if s.users--; s.users <= 0 {
			delete(shared.m, public)
		}
	}
}

func (r *replayCache) name(part []byte) []byte { return append([]byte(r.prefix), part...) }

func openReplayCache(kv KV, prefix string, now time.Time, rnd *mrand.Rand) *replayCache {
	r := &replayCache{set: &bloomSet{lastRotate: now}, kv: kv, rnd: rnd, prefix: prefix}
	r.writeDone = sync.NewCond(&r.mu)
	r.nextFlush = now.Add(r.drawFlush())
	if kv != nil {
		r.load(now)
	}
	return r
}

// load restores the filter; any missing or damaged part leaves an empty filter.
func (r *replayCache) load(now time.Time) {
	kv := r.kv
	if ok, err := kv.Has(r.name([]byte(bloomKey))); err != nil || !ok {
		return
	}
	meta, err := kv.Get(r.name([]byte(bloomKey)))
	if err != nil {
		return
	}
	var loaded bloomSet
	if err := loaded.metaUnmarshal(meta); err != nil {
		return
	}
	for i := range loaded.gens {
		if ok, err := kv.Has(r.name(genKey(i))); err != nil || !ok {
			continue
		}
		data, err := kv.Get(r.name(genKey(i)))
		if err != nil || loaded.gens[i].unmarshal(data) != nil {
			loaded.gens[i].clear()
		}
	}
	*r.set = loaded
	r.set.rotate(now)
}

func (r *replayCache) drawFlush() time.Duration {
	span := int64(replayFlushMax - replayFlushMin)
	if r.rnd != nil {
		return replayFlushMin + time.Duration(r.rnd.Int64N(span+1))
	}
	return replayFlushMin + time.Duration(mrand.Int64N(span+1))
}

// seen records sel and reports whether it was already present in a live generation.
func (r *replayCache) seen(sel []byte, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.set.seen(sel, now)
}

// maybeFlush persists the filter when the flush interval has passed and something changed since
// the last write. The listener's sweep timer calls it even when no packet arrives.
func (r *replayCache) maybeFlush(now time.Time) {
	r.mu.Lock()
	r.set.rotate(now)
	if r.kv == nil || now.Before(r.nextFlush) {
		r.mu.Unlock()
		return
	}
	r.nextFlush = now.Add(r.drawFlush())
	r.persistLocked()
}

// flush persists the filter now (on shutdown).
func (r *replayCache) flush(now time.Time) {
	r.mu.Lock()
	r.set.rotate(now)
	if r.kv == nil {
		r.mu.Unlock()
		return
	}
	// Shutdown must persist synchronously: wait for a write started by the sweep timer, then run
	// one more pass over anything that changed meanwhile.
	for r.persisting {
		r.writeDone.Wait()
	}
	r.persistLocked()
}

// persistLocked writes only the changed generations, then the rotation state, and releases the
// lock before the KV calls. A nothing-changed filter writes nothing (the idle case).
//
// Each snapshot records the generation version. Once the write returns, dirty is cleared only if
// the version is unchanged: a concurrent seen or rotate in the window has already made the
// snapshot stale, so the generation stays dirty and a later pass writes the newer bits. Thus a
// selector added while PutTTL is in flight is never declared persisted. A failed PutTTL leaves
// the generation dirty for the next flush and is reported, so a restart cannot silently reopen
// the replay window.
//
// Only one write may be in flight at a time. A flush that arrives meanwhile sets again and the
// writer makes another pass after it finishes, so an older snapshot can never overwrite a newer
// one and a deferred change is not lost.
func (r *replayCache) persistLocked() {
	for {
		if r.persisting {
			r.again = true
			r.mu.Unlock()
			return
		}
		if !r.set.anyDirty() {
			r.mu.Unlock()
			return
		}
		type part struct {
			gen  int
			key  []byte
			data []byte
			ver  uint64
		}
		var parts []part
		for i := range r.set.gens {
			if g := &r.set.gens[i]; g.dirty {
				parts = append(parts, part{gen: i, key: r.name(genKey(i)), data: g.marshal(), ver: g.ver})
			}
		}
		meta := r.set.metaMarshal()
		kv := r.kv
		r.persisting = true
		r.mu.Unlock()
		for _, p := range parts {
			if err := kv.PutTTL(p.key, p.data, replayTTL); err != nil {
				r.report(err)
				continue
			}
			r.mu.Lock()
			if g := &r.set.gens[p.gen]; g.ver == p.ver {
				g.dirty = false
			} else {
				g.dirty = true
			}
			r.mu.Unlock()
		}
		if err := kv.PutTTL(r.name([]byte(bloomKey)), meta, replayTTL); err != nil {
			r.report(err)
		}
		r.mu.Lock()
		r.persisting = false
		r.writeDone.Broadcast()
		if !r.again {
			r.mu.Unlock()
			return
		}
		r.again = false
	}
}

// report sends a persistence error to the journal. It never carries keys or addresses.
func (r *replayCache) report(err error) {
	if r.onError != nil {
		r.onError(err)
		return
	}
	slog.Warn("noise3: replay cache persist failed", "err", err)
}
