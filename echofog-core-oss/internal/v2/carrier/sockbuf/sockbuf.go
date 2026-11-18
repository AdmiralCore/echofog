// Package sockbuf sizes the kernel buffers of the node's UDP sockets (STREAM-FIX-6, F7).
//
// A key frame of a 4K stream is a few hundred datagrams within milliseconds. The default socket
// buffer of a Linux host is 208 KiB (net.core.rmem_max), about 170 datagrams, and the kernel drops
// the rest before any queue of ours sees it. Tune asks for Wanted and reads back what the kernel
// really granted; Snapshot reports how many sockets stayed below Floor.
package sockbuf

import (
	"log/slog"
	"sync/atomic"
)

const (
	// Wanted is the buffer size asked for each direction.
	Wanted = 8 << 20
	// Floor is the size under which a socket counts as short: 4 MiB holds a key frame burst.
	Floor = 4 << 20
)

// Result is what one socket got. A Got of 0 means the size could not be read back.
type Result struct {
	ReadWanted, WriteWanted int
	ReadGot, WriteGot       int
	ReadErr, WriteErr       error
}

// Short reports that a buffer is below Floor or could not be set.
func (r Result) Short() bool {
	if r.ReadErr != nil || r.WriteErr != nil {
		return true
	}
	return (r.ReadGot > 0 && r.ReadGot < Floor) || (r.WriteGot > 0 && r.WriteGot < Floor)
}

// Stats counts the sockets tuned since the start.
type Stats struct {
	Sockets uint64 // sockets Tune sized
	Short   uint64 // of them, below Floor or refused
	// MinRead and MinWrite are the smallest sizes granted (0 before any socket).
	MinRead, MinWrite uint64
}

var (
	sockets, short    atomic.Uint64
	minRead, minWrite atomic.Uint64
)

// Snapshot returns the counters.
func Snapshot() Stats {
	return Stats{Sockets: sockets.Load(), Short: short.Load(), MinRead: minRead.Load(), MinWrite: minWrite.Load()}
}

// Reset clears the counters (tests).
func Reset() {
	sockets.Store(0)
	short.Store(0)
	minRead.Store(0)
	minWrite.Store(0)
}

type setter interface {
	SetReadBuffer(int) error
	SetWriteBuffer(int) error
}

// Tune sizes the buffers of c (a *net.UDPConn or anything with SetReadBuffer and SetWriteBuffer),
// reads back the granted sizes where the platform lets it, and counts the result. Anything else is
// ignored. It never fails: a small buffer only costs datagrams, and the caller keeps the socket.
func Tune(c any) Result {
	s, ok := c.(setter)
	if !ok {
		return Result{}
	}
	return tune(s, func() (int, int, bool) { return granted(c) })
}

func tune(s setter, read func() (int, int, bool)) Result {
	r := Result{ReadWanted: Wanted, WriteWanted: Wanted}
	r.ReadErr = s.SetReadBuffer(Wanted)
	r.WriteErr = s.SetWriteBuffer(Wanted)
	if rb, wb, ok := read(); ok {
		r.ReadGot, r.WriteGot = rb, wb
	} else {
		if r.ReadErr == nil {
			r.ReadGot = Wanted
		}
		if r.WriteErr == nil {
			r.WriteGot = Wanted
		}
	}
	sockets.Add(1)
	if r.Short() {
		short.Add(1)
		slog.Warn("udp socket buffer below 4 MiB: datagram bursts may be dropped by the kernel (raise net.core.rmem_max / wmem_max)",
			"read", r.ReadGot, "write", r.WriteGot, "wanted", Wanted, "read_err", r.ReadErr, "write_err", r.WriteErr)
	} else {
		slog.Debug("udp socket buffers", "read", r.ReadGot, "write", r.WriteGot)
	}
	lower(&minRead, r.ReadGot)
	lower(&minWrite, r.WriteGot)
	return r
}

func lower(m *atomic.Uint64, v int) {
	if v <= 0 {
		return
	}
	for {
		cur := m.Load()
		if cur != 0 && cur <= uint64(v) {
			return
		}
		if m.CompareAndSwap(cur, uint64(v)) {
			return
		}
	}
}
