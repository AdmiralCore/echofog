package relay

import (
	"log/slog"
	"time"
)

// What the relay tells of the circuits it carries (STREAM-METRICS-1c, spec §2 G).

// SysProbe is what the relay asks of the machine it runs on: the processor time the process has
// used, and the datagrams the UDP sockets lost for lack of buffer. false: the machine does not tell.
type SysProbe interface {
	CPU() (time.Duration, bool)
	UDPBufErrors() (rcv, snd uint64, ok bool)
}

// CircuitRate is one stream circuit over a window. A and B are the circuit's two ends in the order
// they dialed and answered; Kbps figures are of the bytes read from an end (In) and written to the
// other (Out). Backpressure is told by how long the writing to the far end took (Blocked) and what
// waits for it now (Pending): the copying holds one chunk, not a queue.
type CircuitRate struct {
	Mark                           string // a short hash of the circuit's number
	Window                         time.Duration
	InKbpsAB, OutKbpsAB            int
	InKbpsBA, OutKbpsBA            int
	BlockedMsAB, BlockedMsBA       int // time spent in writes to the far end
	MaxWriteMsAB, MaxWriteMsBA     int // the longest write
	PendingBytesAB, PendingBytesBA int
	PacedMsAB, PacedMsBA           int // time the rate limit paced the copying
}

// MetricsReport is what the relay tells of a window: the circuits that carry enough, and the
// node's own processor and UDP buffers.
type MetricsReport struct {
	Rows         []CircuitRate
	CPUPct       *float64 // of one core
	RcvbufErrors *uint64  // datagrams the sockets dropped on receive, in the window
	SndbufErrors *uint64
}

// MetricsTick tells what changed since it was last called; the first call only takes the baseline.
func (s *Server) MetricsTick(now time.Time) MetricsReport { return MetricsReport{} }

// LogMetrics writes a MetricsTick as a line a circuit.
func (s *Server) LogMetrics(log *slog.Logger, now time.Time) {}
