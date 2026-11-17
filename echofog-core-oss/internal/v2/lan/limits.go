package lan

import (
	"container/list"
	"time"
)

// lru is a small bounded map that evicts the least recently used entry. All state of the feature
// that a remote host can grow is held in one of these, so memory is fixed (§7.3).
type lru[K comparable, V any] struct {
	cap int
	m   map[K]*list.Element
	l   *list.List
}

type lruEntry[K comparable, V any] struct {
	k K
	v V
}

func newLRU[K comparable, V any](capacity int) *lru[K, V] {
	return &lru[K, V]{cap: capacity, m: make(map[K]*list.Element, capacity), l: list.New()}
}

func (c *lru[K, V]) Get(k K) (V, bool) {
	if el, ok := c.m[k]; ok {
		c.l.MoveToFront(el)
		return el.Value.(*lruEntry[K, V]).v, true
	}
	var zero V
	return zero, false
}

// Peek reads without changing the order.
func (c *lru[K, V]) Peek(k K) (V, bool) {
	if el, ok := c.m[k]; ok {
		return el.Value.(*lruEntry[K, V]).v, true
	}
	var zero V
	return zero, false
}

func (c *lru[K, V]) Put(k K, v V) {
	if el, ok := c.m[k]; ok {
		el.Value.(*lruEntry[K, V]).v = v
		c.l.MoveToFront(el)
		return
	}
	c.m[k] = c.l.PushFront(&lruEntry[K, V]{k, v})
	if c.l.Len() > c.cap {
		old := c.l.Back()
		c.l.Remove(old)
		delete(c.m, old.Value.(*lruEntry[K, V]).k)
	}
}

func (c *lru[K, V]) Delete(k K) {
	if el, ok := c.m[k]; ok {
		c.l.Remove(el)
		delete(c.m, k)
	}
}

func (c *lru[K, V]) Len() int { return c.l.Len() }

func (c *lru[K, V]) Clear() {
	c.m = make(map[K]*list.Element, c.cap)
	c.l.Init()
}

// bucket is a token bucket.
type bucket struct {
	tokens, rate, burst float64
	last                time.Time
}

func newBucket(rate, burst float64, now time.Time) *bucket {
	return &bucket{tokens: burst, rate: rate, burst: burst, last: now}
}

func (b *bucket) refill(now time.Time) {
	if dt := now.Sub(b.last).Seconds(); dt > 0 {
		b.tokens += dt * b.rate
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
	}
	b.last = now
}

// allow takes one token.
func (b *bucket) allow(now time.Time) bool {
	b.refill(now)
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	return false
}

// recent returns the times of ts that are not older than window, and whether adding one more would stay within max.
func recent(ts []time.Time, now time.Time, window time.Duration) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < window {
			out = append(out, t)
		}
	}
	return out
}
