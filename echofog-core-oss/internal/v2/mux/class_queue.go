package mux

import (
	"github.com/echofog/echofog-core/internal/v2/frame"
	"sync"
	"sync/atomic"
	"time"
)

// Class orders the datagrams of a carrier's send queue: lower is more important. The queue serves a
// lower class first and, when it is full, drops from the highest class first.
type Class uint8

const (
	// ClassAudio is call audio: it goes first and is dropped last.
	ClassAudio Class = iota
	// ClassBase is the base layer of video, and what is not told apart from it.
	ClassBase
	// ClassUpper is the upper temporal layers of video: they go last and are dropped first.
	ClassUpper
	numClasses
)

// ClassOf is the class of a datagram of type typ when the sender says nothing more: audio is audio,
// everything else counts as the base layer.
func ClassOf(typ uint64) Class {
	if typ == frame.DgramCallAudio {
		return ClassAudio
	}
	return ClassBase
}

// ClassCarrier is a carrier whose datagram queue knows the class of what it is given (optional).
type ClassCarrier interface {
	SendDatagramClass(d []byte, class Class) error
}

// MaxDatagramAge is how long a media datagram may wait in a send queue (STREAM-RELAY-DG-1): what is
// older is of no use to a call and would only delay what is newer.
const MaxDatagramAge = 250 * time.Millisecond

type queuedDatagram struct {
	p  []byte
	at time.Time
}

// ClassQueue is a bounded send queue of datagrams with a class each and a bound on age. Take returns
// the oldest datagram of the most important class that has one, dropping what waited longer than the
// age bound; Put on a full queue drops the oldest datagram of the least important class, or the new
// one if none is less important than it. It is safe for concurrent use.
type ClassQueue struct {
	max    int
	maxAge time.Duration

	mu sync.Mutex
	q  [numClasses][]queuedDatagram
	n  int

	aged atomic.Uint64
	full atomic.Uint64
}

// NewClassQueue returns a queue of at most max datagrams, none held longer than maxAge (0: no bound).
func NewClassQueue(max int, maxAge time.Duration) *ClassQueue {
	return &ClassQueue{max: max, maxAge: maxAge}
}

// Put queues p, which the queue keeps. It reports whether p was queued; a datagram that is dropped is
// counted as one of a full queue.
func (c *ClassQueue) Put(p []byte, class Class, now time.Time) bool {
	if class >= numClasses {
		class = ClassUpper
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n >= c.max {
		// make room: from the least important class that has something and is below the new datagram's
		victim := Class(numClasses)
		for k := numClasses - 1; k > class; k-- {
			if len(c.q[k]) > 0 {
				victim = k
				break
			}
		}
		if victim == numClasses {
			c.full.Add(1)
			return false
		}
		c.q[victim] = c.q[victim][1:]
		c.n--
		c.full.Add(1)
	}
	c.q[class] = append(c.q[class], queuedDatagram{p, now})
	c.n++
	return true
}

// Take returns the next datagram to send, or false when the queue holds none that is not too old.
func (c *ClassQueue) Take(now time.Time) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := Class(0); k < numClasses; k++ {
		for len(c.q[k]) > 0 {
			d := c.q[k][0]
			c.q[k] = c.q[k][1:]
			c.n--
			if c.maxAge > 0 && now.Sub(d.at) > c.maxAge {
				c.aged.Add(1)
				continue
			}
			return d.p, true
		}
	}
	return nil, false
}

// Len is how many datagrams the queue holds.
func (c *ClassQueue) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

// Aged counts the datagrams dropped for waiting too long.
func (c *ClassQueue) Aged() uint64 { return c.aged.Load() }

// Full counts the datagrams dropped because the queue was full.
func (c *ClassQueue) Full() uint64 { return c.full.Load() }
