package quicx

import "github.com/apernet/quic-go"

// RelayStreamWindow is the receive window a stream starts with at the listeners of a node that relays
// for others, and the window it keeps while nobody reads it.
const RelayStreamWindow = 64 << 10

// RelayStreamWindowMax is the window a stream that is read may grow to, while the budget lasts.
const RelayStreamWindowMax = 1 << 20

// WindowBudget is what the streams of a process may grow their windows by, all together.
type WindowBudget struct{}

// NewWindowBudget makes a budget of total bytes.
func NewWindowBudget(total uint64) *WindowBudget { return &WindowBudget{} }

// Free is what is left of the budget.
func (b *WindowBudget) Free() uint64 { return 0 }

// RelayWindowBudget is the budget of a relay that carries up to circuits circuits under the soft
// memory limit memLimit (math.MaxInt64 when there is none).
func RelayWindowBudget(memLimit int64, circuits int) uint64 { return 0 }

// BoundStreamWindows bounds the receive windows of the streams of c; nil leaves c as it is.
func BoundStreamWindows(c *quic.Config, b *WindowBudget) {
	if b != nil {
		c.InitialStreamReceiveWindow, c.MaxStreamReceiveWindow = RelayStreamWindow, RelayStreamWindow
	}
}
