package relay

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"log/slog"
	"sync"
	"sync/atomic"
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

// metricsMinKbps is what a circuit has to carry, either way, to be told. One exception: a circuit
// with a write stuck at the far end (bytes pending) is told at any rate; a circuit that hangs while
// it carries next to nothing is what a reader of the log most wants to see.
const metricsMinKbps = 100

// The limits a circuit can hit (circuit.hit).
const (
	hitCircuit int32 = 1
	hitDay     int32 = 2
)

// dirMeter counts what the copying of one direction did. The atomics are touched once a chunk of up
// to 16 KiB, never per byte.
type dirMeter struct {
	in, out    atomic.Uint64
	blockedNs  atomic.Int64 // time inside writes to the far end, finished ones
	maxWriteNs atomic.Int64
	pacedNs    atomic.Int64 // time the rate limit asked the copying to wait
	writeSince atomic.Int64 // when the write now under way began (0: none)
	pending    atomic.Int64 // its bytes
}

func (m *dirMeter) writing(n int) time.Time {
	t := time.Now()
	m.pending.Store(int64(n))
	m.writeSince.Store(t.UnixNano())
	return t
}

func (m *dirMeter) written(started time.Time, n int) {
	d := int64(time.Since(started))
	m.writeSince.Store(0)
	m.pending.Store(0)
	m.blockedNs.Add(d)
	m.out.Add(uint64(n))
	for {
		was := m.maxWriteNs.Load()
		if d <= was || m.maxWriteNs.CompareAndSwap(was, d) {
			return
		}
	}
}

// dirSeen is what one direction had counted when the last tick looked.
type dirSeen struct {
	in, out            uint64
	blockedNs, pacedNs int64
	maxWriteNs         int64
}

func (m *dirMeter) seen() dirSeen {
	blocked := m.blockedNs.Load()
	if since := m.writeSince.Load(); since != 0 { // a write that has not returned is a wait too
		blocked += time.Now().UnixNano() - since
	}
	return dirSeen{in: m.in.Load(), out: m.out.Load(), blockedNs: blocked, pacedNs: m.pacedNs.Load(), maxWriteNs: m.maxWriteNs.Swap(0)}
}

// circuitMark is what a circuit is called in a log: a short hash, never its number.
func circuitMark(cid uint64) string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], cid)
	h := sha256.Sum256(b[:])
	return hex.EncodeToString(h[:4])
}

func kbps(bytes uint64, window time.Duration) int {
	return int(float64(bytes) * 8 / 1000 / window.Seconds())
}

// MetricsTick tells what changed since it was last called; the first call only takes the baseline.
func (s *Server) MetricsTick(now time.Time) MetricsReport {
	var rep MetricsReport
	s.metrics.mu.Lock()
	defer s.metrics.mu.Unlock()
	probe := s.cfg.Probe
	if probe == nil {
		probe = systemProbe{}
	}
	first := s.metrics.at.IsZero()
	window := now.Sub(s.metrics.at)
	if cpu, ok := probe.CPU(); ok {
		if !first && window > 0 {
			pct := float64(cpu-s.metrics.cpu) / float64(window) * 100
			rep.CPUPct = &pct
		}
		s.metrics.cpu = cpu
	}
	if rcv, snd, ok := probe.UDPBufErrors(); ok {
		if !first {
			r, w := rcv-min(rcv, s.metrics.rcv), snd-min(snd, s.metrics.snd)
			rep.RcvbufErrors, rep.SndbufErrors = &r, &w
		}
		s.metrics.rcv, s.metrics.snd = rcv, snd
	}
	s.metrics.at = now

	s.mu.Lock()
	circuits := make([]*circuit, 0, len(s.circuits))
	for _, c := range s.circuits {
		circuits = append(circuits, c)
	}
	s.mu.Unlock()
	for _, c := range circuits {
		if c.mode != ModeStream {
			continue
		}
		ab, ba := c.ab.seen(), c.ba.seen()
		was, wasAt := c.seen, c.seenAt
		c.seen, c.seenAt = [2]dirSeen{ab, ba}, now
		if wasAt.IsZero() || now.Sub(wasAt) <= 0 {
			continue
		}
		w := now.Sub(wasAt)
		row := CircuitRate{Mark: circuitMark(c.cid), Window: w,
			InKbpsAB: kbps(ab.in-was[0].in, w), OutKbpsAB: kbps(ab.out-was[0].out, w),
			InKbpsBA: kbps(ba.in-was[1].in, w), OutKbpsBA: kbps(ba.out-was[1].out, w),
			BlockedMsAB: int((ab.blockedNs - was[0].blockedNs) / 1e6), BlockedMsBA: int((ba.blockedNs - was[1].blockedNs) / 1e6),
			MaxWriteMsAB: int(ab.maxWriteNs / 1e6), MaxWriteMsBA: int(ba.maxWriteNs / 1e6),
			PendingBytesAB: int(c.ab.pending.Load()), PendingBytesBA: int(c.ba.pending.Load()),
			PacedMsAB: int((ab.pacedNs - was[0].pacedNs) / 1e6), PacedMsBA: int((ba.pacedNs - was[1].pacedNs) / 1e6)}
		stuck := row.PendingBytesAB > 0 || row.PendingBytesBA > 0 // the exception to metricsMinKbps
		if max(row.InKbpsAB, row.InKbpsBA) > metricsMinKbps || stuck {
			rep.Rows = append(rep.Rows, row)
		}
	}
	if first {
		rep.Rows = nil
	}
	return rep
}

// metricsState is what MetricsTick keeps between calls.
type metricsState struct {
	mu       sync.Mutex
	at       time.Time
	cpu      time.Duration
	rcv, snd uint64
}

// LogMetrics writes a MetricsTick as a line a circuit, and one for the node when it has anything
// to say. No address, key or circuit number is in them.
func (s *Server) LogMetrics(log *slog.Logger, now time.Time) {
	rep := s.MetricsTick(now)
	for _, r := range rep.Rows {
		log.Info("Relay circuit", "mark", r.Mark, "window_s", r.Window.Seconds(),
			"in_kbps_ab", r.InKbpsAB, "out_kbps_ab", r.OutKbpsAB, "in_kbps_ba", r.InKbpsBA, "out_kbps_ba", r.OutKbpsBA,
			"blocked_ms_ab", r.BlockedMsAB, "blocked_ms_ba", r.BlockedMsBA, "max_write_ms_ab", r.MaxWriteMsAB, "max_write_ms_ba", r.MaxWriteMsBA,
			"pending_bytes_ab", r.PendingBytesAB, "pending_bytes_ba", r.PendingBytesBA, "paced_ms_ab", r.PacedMsAB, "paced_ms_ba", r.PacedMsBA)
	}
	if len(rep.Rows) == 0 && rep.CPUPct == nil && rep.RcvbufErrors == nil {
		return
	}
	attrs := []any{"circuits", len(rep.Rows), "kills_day", s.stats.KillsDay.Load(), "kills_circuit", s.stats.KillsCircuit.Load(),
		"dgram_dropped", s.stats.DatagramsDropped.Load(), "dgram_bad_frame", s.stats.DgramBadFrame.Load(),
		"dgram_no_circuit", s.stats.DgramNoCircuit.Load(), "dgram_not_end", s.stats.DgramNotEnd.Load(),
		"dgram_over_limit", s.stats.DgramOverLimit.Load(), "dgram_send_failed", s.stats.DgramSendFailed.Load()}
	if rep.CPUPct != nil {
		attrs = append(attrs, "cpu_pct", int(*rep.CPUPct*10+0.5)/10.0)
	}
	if rep.RcvbufErrors != nil {
		attrs = append(attrs, "rcvbuf_errors", *rep.RcvbufErrors, "sndbuf_errors", *rep.SndbufErrors)
	}
	log.Info("Relay node", attrs...)
}

// LogRefusals writes how many circuits the relay refused since the call before, by cause; nothing
// when it refused none. The causes stay in this node's journal: a requester learns only "limit" or
// "unavailable" (services.md §6.3).
func (s *Server) LogRefusals(log *slog.Logger) {
	now := [3]uint64{s.stats.LimitRefused.Load(), s.stats.TargetFull.Load(), s.stats.Refused.Load()}
	s.mu.Lock()
	before := s.refusalsLogged
	s.refusalsLogged = now
	s.mu.Unlock()
	limit, full, all := now[0]-before[0], now[1]-before[1], now[2]-before[2]
	if limit == 0 && all == 0 {
		return
	}
	log.Info("relay: refused", "limit", limit, "target_full", full, "unavailable", all-min(full, all))
}
