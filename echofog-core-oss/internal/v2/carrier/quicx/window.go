package quicx

import (
	"context"
	"math"
	"sync"

	"github.com/apernet/quic-go"
)

// RelayStreamWindow is the receive window a stream starts with at the listeners of a node that relays
// for others, and the window it keeps while nobody reads it. What the far ends of its circuits do not
// read stays at the relay; past the window the sender waits.
const RelayStreamWindow = 64 << 10

// RelayStreamWindowMax is the window a stream that is read may grow to while the budget lasts: about
// 80 Mbit/s over a round trip of 100 ms, against 5 at the first window.
const RelayStreamWindowMax = 1 << 20

const (
	// relayWindowBudget is the budget of a process with no soft memory limit.
	relayWindowBudget = 256 << 20
	// minRelayWindowBudget lets some streams grow on the smallest machine.
	minRelayWindowBudget = 64 << 20
)

// RelayWindowBudget is the budget of a relay that carries up to circuits circuits under the soft
// memory limit memLimit (math.MaxInt64 when there is none): a quarter of the limit, less what the
// first windows of the circuits take both ways, which no budget covers.
func RelayWindowBudget(memLimit int64, circuits int) uint64 {
	if memLimit == math.MaxInt64 {
		return relayWindowBudget
	}
	return uint64(max(memLimit/4-2*int64(circuits)*RelayStreamWindow, minRelayWindowBudget))
}

// WindowBudget is what the receive windows of the streams that share it may grow by, all together,
// above their first windows. A stream that grew holds its share until it is done or its connection
// closes: QUIC cannot take back a window it has advertised.
type WindowBudget struct {
	mu   sync.Mutex
	free uint64
	held map[*quic.Conn]map[quic.StreamID]uint64
}

// NewWindowBudget makes a budget of total bytes.
func NewWindowBudget(total uint64) *WindowBudget {
	return &WindowBudget{free: total, held: make(map[*quic.Conn]map[quic.StreamID]uint64)}
}

// Free is what is left of the budget.
func (b *WindowBudget) Free() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.free
}

func (b *WindowBudget) take(c *quic.Conn, id quic.StreamID, delta uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if delta > b.free {
		return false
	}
	streams := b.held[c]
	if _, grown := streams[id]; !grown && len(streams) >= RelayGrownStreams {
		return false
	}
	if streams == nil {
		streams = make(map[quic.StreamID]uint64)
		b.held[c] = streams
		context.AfterFunc(c.Context(), func() { b.closed(c) })
	}
	streams[id] += delta
	b.free -= delta
	return true
}

func (b *WindowBudget) completed(c *quic.Conn, id quic.StreamID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.free += b.held[c][id]
	delete(b.held[c], id) // the entry of the connection stays until it closes
}

func (b *WindowBudget) closed(c *quic.Conn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, n := range b.held[c] {
		b.free += n
	}
	delete(b.held, c)
}

// BoundStreamWindows makes the streams of c start at RelayStreamWindow and grow to
// RelayStreamWindowMax out of b, instead of from 2 MiB to 6 MiB each. A nil b leaves c as it is.
func BoundStreamWindows(c *quic.Config, b *WindowBudget) {
	if b == nil {
		return
	}
	c.InitialStreamReceiveWindow, c.MaxStreamReceiveWindow = RelayStreamWindow, RelayStreamWindowMax
	c.AllowStreamWindowIncrease, c.StreamCompleted = b.take, b.completed
}

// RelayGrownStreams is how many streams of one connection may be above their first window, so that
// one session cannot take the whole budget.
const RelayGrownStreams = 8
