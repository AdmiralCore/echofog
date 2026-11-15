package node

import "sync"

// callNodeBook remembers which account stands behind a device that opened or accepted a call/2 stream. It
// is bounded: when it is full it forgets everything and learns again from the next streams, since a
// signal from a device always comes over a stream that has just been noted.
type callNodeBook struct {
	mu sync.Mutex
	m  map[[32]byte][32]byte
}

const maxCallNodes = 4096

func (b *callNodeBook) note(device, node [32]byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.m == nil || len(b.m) >= maxCallNodes {
		b.m = make(map[[32]byte][32]byte)
	}
	b.m[device] = node
}

func (b *callNodeBook) get(device [32]byte) ([32]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n, ok := b.m[device]
	return n, ok
}
