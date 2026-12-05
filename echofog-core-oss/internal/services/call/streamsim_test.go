package call

import (
	"container/heap"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// Stream rate simulator (STREAM-SIM-1). It runs the real rate control of a broadcaster in virtual
// time: rateTickLocked (rate.go: next, the heavy-report cap) with viewersLocked (feedback.go: the
// worst and the weak viewer), childLayers (layers.go) at the broadcaster and at every relay, and
// media.CongestionOf (media/feedback.go) through simMeter, a copy of media's rxMeter that
// streamsim_meter_test.go checks against the real one. What carries the stream is a model:
//
//   - every node has one egress, as a stand container has: netem loss (Bernoulli or
//     Gilbert-Elliott) and delay, then a tbf shaper (rate, burst, a queue of so many ms) or a
//     policer (a token bucket, no queue); reports and NACKs see the loss and the delay;
//   - the encoder of the stand's bot: frames at the frame rate, a keyframe every KeyEveryS and on
//     a request, sizes scaled to the rate the control sets, L1T3 layers, paced at 2.5x the rate;
//   - units of 1100 bytes, FEC parity per group of 10 (4 in a keyframe) in 4 lanes per layer class,
//     NACK after 20 ms and again after 90 ms (growing with the round trip), a keyframe request when a
//     gap outlives the reorder wait, hop by hop through the relays;
//   - the tree: the broadcaster feeds Fanout viewers, each next viewer is a child of the first
//     relay with room for RelayFanout children (breadth first);
//   - a viewer counts a frame as the stand's bot does: when its last unit comes before any unit of
//     a later frame.
//
// What it does not model: the broadcaster's own send queue (VideoPressure reads the real
// dispatcher, which sees nothing here: the queue part of the grade is always clean), the carrier's
// congestion control, CPU of the hosts, reordering, weak viewers moving in the tree, audio. With
// simScenario.Carrier (STREAM-SIM-1c) every copy rides the carrier's queue and pacer
// (streamsim_carrier_test.go) and the room's pressure is the outbox's, clean as on the stand.
// Time is int64 microseconds from the start of the stream.

const (
	simUnitBytes = 1100
	simPace      = 2.5              // the bot's pacer: 2.5x the rate
	simTickUs    = int64(100_000)   // manager tick (tickInterval)
	simWarmUs    = int64(8_000_000) // the judge's warm-up after the first frame
	simFreezeUs  = int64(200_000)   // a gap between frames over this is a freeze
	simRingUs    = int64(time.Second / time.Microsecond)
	simKeyGapUs  = int64(media.KeyframePending / time.Microsecond)
	simStream    = "s"
	simMaxReport = signaling.MaxFeedbackReports
)

var simBase = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

// The wire (simScenario.Wire, STREAM-SIM-1b). A unit is one RTP packet of the stand's bot, of its
// mtu: the unit budget of a stream ID like the bot's under the 1232-byte datagram floor
// (callnet.MaxDatagram), at most 1200. It carries video after the RTP header, the layer mark and
// FU-A; sealing adds the media header, nonce, tag and the sender's signature; the carrier adds its
// share per datagram. That share is an estimate from the constants, not a measurement (the stand
// does not log wire bytes): the mux seal 24 and frame ~3, QUIC's short header, datagram frame and
// tag ~30, noise3 22, UDP/IPv4 28, Ethernet 14 (tbf counts the frame).
const (
	simStreamID = "screen_s1"
	simFloor    = 1232
	simCarrierB = 121
)

var (
	simWireRTP   = min(media.VideoUnitBudgetFor(len(simStreamID), simFloor), 1200)
	simWireVideo = simWireRTP - 12 - videolayer.ExtensionLen - 2
	simWireUnit  = simWireRTP + media.UnitSigLen + media.SealOverhead(len(simStreamID)) + simCarrierB
)

// simGE is netem's gemodel: P good->bad, R bad->good, the loss in the bad and in the good state.
type simGE struct{ P, R, LossBad, LossGood float64 }

// simLink is a node's egress.
type simLink struct {
	DelayMs  float64 // one way
	Loss     float64
	GE       *simGE
	RateKbps float64 // 0: no limit
	Police   bool    // a token bucket that drops, not a shaper that queues
	BurstB   int     // 0: 48 KB, the stand's tbf
	QueueMs  float64 // 0: 60 ms, the stand's tbf latency
}

// simChange sets a node's egress at a time; node 0 is the broadcaster.
type simChange struct {
	AtS  float64
	Node int
	Link simLink
}

type simScenario struct {
	// STREAM-SIM-1c (streamsim_carrier_test.go)
	Carrier         bool // every copy rides a carrier (simCarrier) before the egress
	CarrierPressure bool // counterfactual: the broadcaster's carrier drops are the rate control's queue; false: as the stand, never

	Name         string
	Seed         int64
	Seconds      float64
	Fps          int
	PresetKbps   int
	KeyEveryS    float64 // 0: 2 s (PIC-KF-1: 10 for the stream of a source that asks for rewind key pictures every 10 s; Trace 1080p60-k10)
	KeyRatio     float64 // a keyframe is this many non-key frames; 0: 4.4 (the stand's 1080p60-k2 trace; 1440p144-k2 and 2160p60-k2: 5.4). The same for KeyEveryS 2 and 10: the keyframe's bytes are the picture's, not the interval's (1080p60-k10 has it at 4.6 mean frames)
	Viewers      int
	Fanout       int // the broadcaster's children; 0: all viewers
	RelayFanout  int // 0: 2
	Link         simLink
	Streamer     *simLink // the broadcaster's egress, if not Link
	Changes      []simChange
	ReleaseAtS   float64 // when a limit is lifted, for the recovery figures; 0: none
	LimitedFromS float64 // when the limit starts, for the over-capacity share
	ReportLagMs  float64 // extra delay of every report on its way up
	Flat         bool    // no temporal layers
	// STREAM-SIM-1b
	Trace         *simTrace       // the frames of a stand trace, looped and scaled to the rate as the bot does; nil: KeyRatio
	T0Ratio       float64         // a base frame is this many mean frames, the upper ones smaller (the mean kept); 0: as the source
	Wire          bool            // the egress carries the wire's bytes: headers, seal, signature, carrier (simWireUnit)
	Ingress       map[int]simLink // a viewer's own downlink after its parent's egress
	Hostile       []int           // viewers whose own reports lie from HostileFromS on
	HostileFromS  float64
	HostileFb     media.Feedback
	HostileEvery  int     // one lie in this many reports, the truth between; 0: every one
	HostileUntilS float64 // the lies stop here; 0: they go on
	// FirstLoss: viewers report their first_loss, so the broadcaster's parity share follows it and takes its room from the
	// encoder. The model's own parity stays the fixed XOR whatever the share.
	FirstLoss bool
}

// simResult is what the stand's judge reads, and a little more.
type simResult struct {
	FinalKbps    float64 // median rate of the last 10 s
	MinKbps      float64 // lowest rate after the first 10 s
	FpsMedian    float64 // lowest over viewers of the median per-second fps after warm-up
	FpsMin       int     // lowest per-second fps of any viewer after warm-up
	Freezes      int     // gaps over 200 ms after warm-up, all viewers
	FreezeMaxMs  int
	OverCap      float64 // share of rate ticks under a limit in which the rate times the copies on the limited egress was above it
	RecoverFpsS  float64 // after ReleaseAtS: seconds until every viewer had a second at 95 % fps; -1 never
	RecoverRateS float64 // after ReleaseAtS: seconds until the rate reached 95 % of the preset; -1 never
	// ... and until what the broadcaster sends, the encoder's rate and the parity share on it, did; -1 never
	RecoverSentS float64
	ShareMax     float64 // the most parity share the broadcaster set
	Resends      int
	KeyReqs      int
	LayerCuts    int
	Rates        []float64 // the rate at every rate tick
	// STREAM-SIM-1b
	RateT       []float64 // the time of each of Rates, s
	Freezes1s   int       // gaps over 1 s after warm-up, all viewers
	FpsOthers   float64   // FpsMedian of the viewers with no Ingress of their own
	OverCapWire float64   // share of the seconds under a limit on the broadcaster's egress in which its offered wire bytes were above it
	// per second, on the broadcaster's egress: kbit/s offered and sent, its limit (0: none), the
	// longest queue a packet met (ms); and what the encoder made (kbit/s)
	WireOffer, WireSent, CapKbps, QueueMs, EncKbps []float64
	// STREAM-SIM-1c: datagrams the carriers dropped (all, the broadcaster's), and the drops the rate
	// control's queue read last
	CarrierDrops, CarrierDropsOut int
	QueueDrops                    uint64
}

// ---------------------------------------------------------------- the egress

type simEgress struct {
	cfg    simLink
	free   float64 // shaper: µs when it has sent all it was given (fluid)
	tokens float64 // policer
	tokAt  int64
	bad    bool
	lastQ  int64 // µs the last packet sent waited in the shaper
}

// lose draws netem's loss.
func (e *simEgress) lose(rng *rand.Rand) bool {
	if g := e.cfg.GE; g != nil {
		if e.bad {
			if rng.Float64() < g.R {
				e.bad = false
			}
		} else if rng.Float64() < g.P {
			e.bad = true
		}
		p := g.LossGood
		if e.bad {
			p = g.LossBad
		}
		return rng.Float64() < p
	}
	return e.cfg.Loss > 0 && rng.Float64() < e.cfg.Loss
}

// send puts a packet on the egress at now; it returns when it arrives, or false if it is lost.
// shaped is false for the small signals, which do not queue behind media.
func (e *simEgress) send(rng *rand.Rand, now int64, size int, shaped bool) (int64, bool) {
	if e.lose(rng) {
		return 0, false
	}
	depart := now
	if r := e.cfg.RateKbps; r > 0 && shaped {
		perUs := r * 125 / 1e6 // bytes per µs
		burst := float64(e.cfg.BurstB)
		if burst == 0 {
			burst = 48 << 10
		}
		if e.cfg.Police {
			e.tokens = min(burst, e.tokens+float64(now-e.tokAt)*perUs)
			e.tokAt = now
			if e.tokens < float64(size) {
				return 0, false
			}
			e.tokens -= float64(size)
		} else {
			q := e.cfg.QueueMs
			if q == 0 {
				q = 60
			}
			free := max(e.free, float64(now)-burst/perUs) + float64(size)/perUs
			if free-float64(now) > q*1000 {
				return 0, false
			}
			e.free = free
			depart = max(now, int64(math.Ceil(free)))
		}
	}
	e.lastQ = depart - now
	return depart + int64(e.cfg.DelayMs*1000), true
}

// ---------------------------------------------------------------- units and groups

type simUnit struct {
	seq    uint32
	frame  int
	tid    uint8
	last   bool
	size   int
	wire   int    // bytes on the wire (size without Wire)
	ts     uint32 // sealing time, ms on the broadcaster's clock
	sealed int64
	group  int
	pos    [3]uint32 // the unit's place in each layer space (base, base+middle, all)
}

type simGroup struct {
	members []uint32
	class   uint8
	opened  int64
	size    int
}

// space is the index of a cap's numbering.
func simSpace(c uint8) int {
	switch c {
	case 0:
		return 0
	case 1:
		return 1
	}
	return 2
}

// ---------------------------------------------------------------- nodes

type simOut struct {
	cap   uint8 // the cap in force for this child (from a base frame on)
	frame int   // the frame the cap was last looked at
	cl    *childLayers
}

type simRep struct {
	fb media.Feedback
	at int64
}

type simNode struct {
	parent  int
	kids    []int
	eg      simEgress
	in      *simEgress // its own downlink, if any
	fbN     int        // its own reports so far
	phase   int64
	have    []bool
	gotIn   map[int]int
	parity  map[int]bool
	out     map[int]*simOut
	space   int // the layer space this node gets its units in
	started bool
	highest uint32
	asked   map[uint32]bool // units asked for (first NACK done)
	meter   *simMeter
	lastFb  int64
	own     media.Congestion
	reps    map[int]simRep
	lastKey int64
	// frames, as the bot counts them
	maxFrame  int
	firstDone int64
	lastDone  int64
	perSec    map[int64]int
	freezes   int
	freezes1s int
	freezeMax int64
	cars      map[int]*simCarrier // by child (STREAM-SIM-1c)
}

// ---------------------------------------------------------------- events

const (
	evFrame = iota
	evSeal
	evMedia
	evParity
	evCheck
	evNack
	evReport
	evTick
	evChange
	evKeyReq
	evWire // a datagram leaves a carrier for the egress (STREAM-SIM-1c)
)

type simEv struct {
	at   int64
	ord  uint64
	kind uint8
	node int
	peer int
	seq  uint32
	n    int
	t0   int64
	reps []simRepOf
	next *simEv // evWire: what arrives
}

type simRepOf struct {
	viewer int
	fb     media.Feedback
}

type simQueue []*simEv

func (q simQueue) Len() int { return len(q) }
func (q simQueue) Less(i, j int) bool {
	if q[i].at != q[j].at {
		return q[i].at < q[j].at
	}
	return q[i].ord < q[j].ord
}
func (q simQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *simQueue) Push(x any)   { *q = append(*q, x.(*simEv)) }
func (q *simQueue) Pop() any {
	old := *q
	e := old[len(old)-1]
	*q = old[:len(old)-1]
	return e
}

// ---------------------------------------------------------------- the run

type simRun struct {
	nowUs        int64  // the time of the rate tick under way
	offeredBytes uint64 // video the encoder has produced

	sc    simScenario
	rng   *rand.Rand
	q     simQueue
	ord   uint64
	nodes []*simNode
	units []*simUnit
	grps  []*simGroup
	open  map[[2]int]int // (class, lane) -> open group
	lane  [3]int
	pos   [3]uint32
	// encoder
	frame     int
	kbps      float64
	pacerFree int64
	forceKey  bool
	lastKeyAt int64
	res       simResult
	overN     int // rate ticks under a limit over it, and all of them
	limN      int
	// the real rate control
	cm   *CallManager
	room *ActiveRoomState
	ids  []types.PeerID
}

func (s *simRun) at(at int64, e *simEv) {
	s.ord++
	e.at, e.ord = at, s.ord
	heap.Push(&s.q, e)
}

func (s *simRun) wall(us int64) time.Time { return simBase.Add(time.Duration(us) * time.Microsecond) }
func (s *simRun) ms(us int64) int64       { return simBase.UnixMilli() + us/1000 }

func (s *simRun) has(n *simNode, seq uint32) bool { return int(seq) < len(n.have) && n.have[seq] }

func (s *simRun) mark(n *simNode, seq uint32) {
	for int(seq) >= len(n.have) {
		n.have = append(n.have, false)
	}
	n.have[seq] = true
}

// rtt is the round trip of the hop to a node's parent, for the NACK timers.
func (s *simRun) rtt(n *simNode) time.Duration {
	ms := s.nodes[n.parent].eg.cfg.DelayMs + n.eg.cfg.DelayMs
	return time.Duration(ms * float64(time.Millisecond))
}

// runSim plays one scenario through the rate control of rig's manager.
func runSim(rig *simRig, sc simScenario) simResult {
	if sc.KeyEveryS == 0 {
		sc.KeyEveryS = 2
	}
	if sc.KeyRatio == 0 {
		sc.KeyRatio = 4.4
	}
	if sc.Fanout == 0 {
		sc.Fanout = sc.Viewers
	}
	if sc.RelayFanout == 0 {
		sc.RelayFanout = 2
	}
	s := &simRun{sc: sc, rng: rand.New(rand.NewSource(sc.Seed)), open: map[[2]int]int{}, cm: rig.cm}
	s.res.RecoverFpsS, s.res.RecoverRateS, s.res.RecoverSentS = -1, -1, -1
	n := sc.Viewers + 1
	for i := 0; i < n; i++ {
		nd := &simNode{parent: -1, gotIn: map[int]int{}, parity: map[int]bool{}, out: map[int]*simOut{}, space: 2,
			asked: map[uint32]bool{}, meter: newSimMeter(), reps: map[int]simRep{}, maxFrame: -1, perSec: map[int64]int{},
			phase: s.rng.Int63n(simTickUs), lastKey: -simKeyGapUs}
		nd.eg = simEgress{cfg: sc.Link}
		if i == 0 && sc.Streamer != nil {
			nd.eg.cfg = *sc.Streamer
		}
		if l, ok := sc.Ingress[i]; ok && i > 0 {
			nd.in = &simEgress{cfg: l}
		}
		s.nodes = append(s.nodes, nd)
		var id types.PeerID
		id[0], id[1] = 0x5a, byte(i)
		s.ids = append(s.ids, id)
	}
	s.nodes[0].phase = 0
	// the tree, breadth first
	next := 1
	for v := 1; v < n; v++ {
		if v <= sc.Fanout {
			s.link(0, v)
			continue
		}
		for len(s.nodes[next].kids) >= sc.RelayFanout {
			next++
		}
		s.link(next, v)
	}
	// the broadcaster's manager
	rig.cm.mu.Lock()
	defer func() {
		s.room.localStreams = map[string]signaling.StreamAnnouncePayload{}
		s.room.feedback, s.room.paths = map[string]map[types.PeerID]viewerReport{}, map[string]map[types.PeerID]*viewerPath{}
		s.room.pressure, s.room.offered, s.room.queueDelay = nil, nil, nil
		rig.cm.pending = nil
		rig.cm.mu.Unlock()
	}()
	s.room = rig.cm.activeRoom
	s.room.localStreams = map[string]signaling.StreamAnnouncePayload{simStream: {StreamID: simStream, MediaType: "screen", BitrateKbps: sc.PresetKbps}}
	s.room.feedback = map[string]map[types.PeerID]viewerReport{}
	s.room.paths = map[string]map[types.PeerID]*viewerPath{}
	s.room.sendRate, s.room.fec = sendRateState{}, nil
	s.room.offered = func() uint64 { return s.offeredBytes }
	s.room.queueDelay = s.queueDelay
	if sc.Carrier {
		s.room.pressure = s.pressure
	}
	s.kbps = float64(sc.PresetKbps)

	end := int64(sc.Seconds * 1e6)
	secs := int(math.Ceil(sc.Seconds)) + 1
	s.res.WireOffer, s.res.WireSent, s.res.CapKbps = make([]float64, secs), make([]float64, secs), make([]float64, secs)
	s.res.QueueMs, s.res.EncKbps = make([]float64, secs), make([]float64, secs)
	s.at(0, &simEv{kind: evFrame})
	for i := range s.nodes {
		s.at(s.nodes[i].phase, &simEv{kind: evTick, node: i})
	}
	for i := range sc.Changes {
		s.at(int64(sc.Changes[i].AtS*1e6), &simEv{kind: evChange, n: i})
	}
	for s.q.Len() > 0 {
		e := heap.Pop(&s.q).(*simEv)
		if e.at > end {
			break
		}
		s.handle(e)
	}
	s.finish(end)
	return s.res
}

func (s *simRun) link(parent, kid int) {
	s.nodes[kid].parent = parent
	s.nodes[parent].kids = append(s.nodes[parent].kids, kid)
	s.nodes[parent].out[kid] = &simOut{cap: videolayer.All, frame: -1, cl: newChildLayers()}
}

func (s *simRun) handle(e *simEv) {
	now := e.at
	switch e.kind {
	case evFrame:
		s.encode(now)
	case evSeal:
		s.seal(now, e.seq)
	case evMedia:
		s.arrive(now, e.node, e.seq, false)
	case evParity:
		s.parityIn(now, e.node, e.n)
	case evCheck:
		s.check(now, e.node, e.seq, e.n, e.t0)
	case evNack:
		s.nackIn(now, e.node, e.peer, e.seq)
	case evReport:
		s.reportIn(now, e.node, e.peer, e.reps)
	case evTick:
		s.tick(now, e.node)
		s.at(now+simTickUs, &simEv{kind: evTick, node: e.node})
	case evChange:
		c := s.sc.Changes[e.n]
		s.nodes[c.Node].eg.cfg = c.Link
	case evKeyReq:
		if now-s.lastKeyAt >= int64(250_000) {
			s.forceKey = true
		}
	case evWire:
		if at, ok := s.carry(now, e.node, e.peer, e.n); ok {
			s.at(at, e.next)
		}
	}
}

// encode makes the next frame and hands its units to the pacer.
func (s *simRun) encode(now int64) {
	f := s.frame
	s.frame++
	s.at(now+int64(1e6)/int64(s.sc.Fps), &simEv{kind: evFrame})
	var key bool
	var size float64
	if tr := s.sc.Trace; tr != nil {
		// the stand's bot (cmd/efv2 playTrace): the trace's frame, a requested keyframe the trace's
		// average one, scaled by the rate over the trace's own
		fr := tr.Frames[f%len(tr.Frames)]
		key, size = fr.K, float64(fr.S)
		if s.forceKey {
			key, size = true, tr.avgKey
		}
		size *= s.kbps / tr.Kbps
	} else {
		gop := s.sc.KeyEveryS * float64(s.sc.Fps)
		key = s.forceKey || f%int(gop) == 0
		mean := s.kbps * 125 / float64(s.sc.Fps) // bytes of an average frame
		size = mean * gop / (gop - 1 + s.sc.KeyRatio)
		if key {
			size *= s.sc.KeyRatio
		}
	}
	s.forceKey = false
	defer func() { s.offeredBytes += uint64(size) }() // what the rate control reads as the encoder's
	if key {
		s.lastKeyAt = now
	}
	tid := uint8(0)
	if !s.sc.Flat && !key {
		switch {
		case f%4 == 0:
		case f%4 == 2:
			tid = 1
		default:
			tid = 2
		}
		// big base frames: one in four is T0, so the others give up (T0Ratio-1)/3 each
		if r := s.sc.T0Ratio; r > 0 {
			if tid == 0 {
				size *= r
			} else {
				size *= (4 - r) / 3
			}
		}
	}
	if sec := int(now / 1_000_000); sec < len(s.res.EncKbps) {
		s.res.EncKbps[sec] += size * 8 / 1000
	}
	video, hdr, wire := float64(simUnitBytes), 0, 0
	if s.sc.Wire {
		video, hdr, wire = float64(simWireVideo), simWireRTP-simWireVideo, simWireUnit-simWireRTP
	}
	units := max(1, int(math.Ceil(size/video)))
	per := int(size) / units
	pace := simPace * s.kbps * 125 / 1e6 // bytes per µs
	s.pacerFree = max(s.pacerFree, now)
	for i := 0; i < units; i++ {
		sz := max(per, 200) + hdr
		u := &simUnit{seq: uint32(len(s.units)), frame: f, tid: tid, last: i == units-1, size: sz, wire: sz + wire}
		for sp := range 3 {
			if sp == 2 || int(tid) <= sp {
				s.pos[sp]++
			}
			u.pos[sp] = s.pos[sp]
		}
		s.units = append(s.units, u)
		s.pacerFree += int64(float64(u.size) / pace)
		u.group = s.groupOf(u, key, s.pacerFree)
		s.at(s.pacerFree, &simEv{kind: evSeal, seq: u.seq})
	}
	// groups left open too long go out as they are, in the order they opened (a map's order would
	// change the order of the losses drawn: one seed, two runs)
	var stale [][2]int
	for k, g := range s.open {
		if now-s.grps[g].opened > int64(100_000) {
			stale = append(stale, k)
		}
	}
	slices.SortFunc(stale, func(a, b [2]int) int { return s.open[a] - s.open[b] })
	for _, k := range stale {
		s.at(max(now, s.pacerFree), &simEv{kind: evParity, node: 0, n: s.open[k]})
		delete(s.open, k)
	}
}

// groupOf deals a unit to a FEC group: lanes in turn, per layer class.
func (s *simRun) groupOf(u *simUnit, key bool, at int64) int {
	lane := s.lane[u.tid] % 4
	s.lane[u.tid]++
	k := [2]int{int(u.tid), lane}
	g, ok := s.open[k]
	if !ok {
		g = len(s.grps)
		s.grps = append(s.grps, &simGroup{class: u.tid, opened: at, size: 10})
		if key {
			s.grps[g].size = 4
		}
		s.open[k] = g
	}
	gr := s.grps[g]
	gr.members = append(gr.members, u.seq)
	if len(gr.members) >= gr.size {
		delete(s.open, k)
		s.at(at, &simEv{kind: evParity, node: 0, n: g})
	}
	return g
}

// seal is a unit leaving the broadcaster's pacer: it goes to every child its cap lets it.
func (s *simRun) seal(now int64, seq uint32) {
	u := s.units[seq]
	u.sealed = now
	u.ts = uint32(s.ms(now))
	s.mark(s.nodes[0], seq)
	s.forward(now, 0, u)
}

// forward sends a unit a node has to its children.
func (s *simRun) forward(now int64, from int, u *simUnit) {
	nd := s.nodes[from]
	for _, k := range nd.kids {
		o := nd.out[k]
		if u.tid == 0 && u.frame != o.frame {
			o.cap, o.frame = o.cl.cap, u.frame // a cap changes from a base frame on
		}
		if u.tid > o.cap {
			continue
		}
		s.sendUnit(now, from, k, u)
	}
}

func (s *simRun) sendUnit(now int64, from, to int, u *simUnit) {
	s.emit(now, from, to, u.wire, &simEv{kind: evMedia, node: to, seq: u.seq})
}

// carry takes a packet of media from a node to its child: its egress, then the child's own
// downlink if it has one. The broadcaster's egress is counted per second.
func (s *simRun) carry(now int64, from, to, wire int) (int64, bool) {
	eg := &s.nodes[from].eg
	at, ok := eg.send(s.rng, now, wire, true)
	if from == 0 {
		if sec := int(now / 1_000_000); sec < len(s.res.WireOffer) {
			kb := float64(wire) * 8 / 1000
			s.res.WireOffer[sec] += kb
			s.res.CapKbps[sec] = eg.cfg.RateKbps
			if ok {
				s.res.WireSent[sec] += kb
				s.res.QueueMs[sec] = max(s.res.QueueMs[sec], float64(eg.lastQ)/1000)
			}
		}
	}
	if in := s.nodes[to].in; ok && in != nil {
		at, ok = in.send(s.rng, at, wire, true)
	}
	return at, ok
}

// spaceFor is the layer space a child gets from its parent now.
func (s *simRun) spaceFor(to int) int {
	p := s.nodes[s.nodes[to].parent]
	return min(p.space, simSpace(p.out[to].cap))
}

// arrive takes a unit at a node, from the wire or rebuilt from a parity.
func (s *simRun) arrive(now int64, at int, seq uint32, rebuilt bool) {
	nd := s.nodes[at]
	if s.has(nd, seq) {
		return
	}
	s.mark(nd, seq)
	u := s.units[seq]
	sp := s.spaceFor(at)
	pos := u.pos[sp]
	if sp != nd.space {
		if nd.meter.started {
			nd.meter.highest = pos - 1
		}
		if nd.started {
			nd.highest = pos - 1
		}
		nd.space = sp
	}
	nd.meter.add(pos, u.ts, u.size, s.ms(now))
	// a gap in the numbering: the units in it are asked for after nackDelay
	if !nd.started {
		nd.started, nd.highest = true, pos
	} else if int32(pos-nd.highest) > 0 {
		if gap := pos - nd.highest - 1; gap > 64 {
			s.keyRequest(now, nd)
		} else {
			for p := nd.highest + 1; p < pos; p++ {
				if m := s.unitAt(sp, p, seq); m >= 0 && !s.has(nd, uint32(m)) {
					s.at(now+int64(20_000), &simEv{kind: evCheck, node: at, seq: uint32(m), n: 0, t0: now})
				}
			}
		}
		nd.highest = pos
	}
	s.frameIn(now, nd, u)
	g := u.group
	nd.gotIn[g]++
	s.rebuild(now, at, g)
	s.forward(now, at, u)
}

// unitAt finds the unit at a place of a layer space, looking back from seq.
func (s *simRun) unitAt(sp int, pos uint32, from uint32) int {
	for i := int(from); i >= 0 && from-uint32(i) < 4096; i-- {
		if s.units[i].pos[sp] == pos && (sp == 2 || int(s.units[i].tid) <= sp) {
			return i
		}
		if s.units[i].pos[sp] < pos {
			break
		}
	}
	return -1
}

func (s *simRun) frameIn(now int64, nd *simNode, u *simUnit) {
	if u.frame < nd.maxFrame {
		return // late: the bot leaves it out
	}
	nd.maxFrame = u.frame
	if !u.last {
		return
	}
	if nd.firstDone == 0 {
		nd.firstDone = max(now, 1)
	}
	if nd.lastDone > 0 && now-nd.firstDone >= simWarmUs {
		if gap := now - nd.lastDone; gap > simFreezeUs {
			nd.freezes++
			nd.freezeMax = max(nd.freezeMax, gap)
			if gap > 1_000_000 {
				nd.freezes1s++
			}
		}
	}
	nd.lastDone = now
	nd.perSec[now/1_000_000]++
}

// parityIn takes a group's parity at a node (node 0: the broadcaster closed the group).
func (s *simRun) parityIn(now int64, at int, g int) {
	nd := s.nodes[at]
	if at != 0 {
		if nd.parity[g] {
			return
		}
		nd.parity[g] = true
		s.rebuild(now, at, g)
	}
	gr := s.grps[g]
	for _, k := range nd.kids {
		if gr.class > nd.out[k].cap {
			continue
		}
		size := simUnitBytes + 30
		if s.sc.Wire {
			size = simWireUnit // a parity is as long as the group's longest unit, plus its own header
		}
		s.emit(now, at, k, size, &simEv{kind: evParity, node: k, n: g})
	}
}

// rebuild restores the one unit of a group a node misses once it has the parity.
func (s *simRun) rebuild(now int64, at int, g int) {
	nd := s.nodes[at]
	gr := s.grps[g]
	if !nd.parity[g] || nd.gotIn[g] != len(gr.members)-1 {
		return
	}
	for _, m := range gr.members {
		if !s.has(nd, m) {
			s.arrive(now, at, m, true)
			return
		}
	}
}

// check is a NACK timer of a unit a node misses.
func (s *simRun) check(now int64, at int, seq uint32, attempt int, t0 int64) {
	nd := s.nodes[at]
	if s.has(nd, seq) {
		return
	}
	rtt := s.rtt(nd)
	wait := min(max(2*rtt+80*time.Millisecond, 200*time.Millisecond), 900*time.Millisecond)
	retry := min(max(rtt*6/5+30*time.Millisecond, 90*time.Millisecond), 400*time.Millisecond)
	if now-t0 >= int64(wait/time.Microsecond) {
		s.keyRequest(now, nd)
		return
	}
	if !nd.asked[seq] {
		nd.asked[seq] = true
		nd.meter.lost++ // rxMeters.lost: asked for the first time
	}
	if t, ok := nd.eg.send(s.rng, now, 60, false); ok {
		s.at(t, &simEv{kind: evNack, node: nd.parent, peer: at, seq: seq})
	}
	s.at(now+int64(retry/time.Microsecond), &simEv{kind: evCheck, node: at, seq: seq, n: attempt + 1, t0: t0})
}

// nackIn is a parent asked for a unit: it resends from its ring if it has it.
func (s *simRun) nackIn(now int64, at, child int, seq uint32) {
	nd := s.nodes[at]
	u := s.units[seq]
	if !s.has(nd, seq) || now-u.sealed > simRingUs {
		return
	}
	s.res.Resends++
	s.sendUnit(now, at, child, u)
}

func (s *simRun) keyRequest(now int64, nd *simNode) {
	if now-nd.lastKey < simKeyGapUs {
		return
	}
	nd.lastKey = now
	s.res.KeyReqs++
	s.at(now+int64(s.nodes[0].eg.cfg.DelayMs*1000), &simEv{kind: evKeyReq})
}

// tick is a node's manager tick: feedback (viewers), layers (senders), rate (the broadcaster).
func (s *simRun) tick(now int64, at int) {
	nd := s.nodes[at]
	if at != 0 && now-nd.lastFb >= int64(media.FeedbackInterval/time.Microsecond) {
		since := time.Duration(now-nd.lastFb) * time.Microsecond
		nd.lastFb = now
		if nd.meter.started {
			fb := nd.meter.window(min(since, 2*media.FeedbackInterval))
			if !s.sc.FirstLoss {
				fb.FirstLoss = 0 // the model's parity is fixed: without this the share stays none
			}
			nd.own = fb.Level
			if s.lies(at, now) {
				fb = s.sc.HostileFb // what it tells, not what it has: its own layers still follow the truth
			}
			reps := []simRepOf{{at, fb}}
			for _, v := range s.subtree(at) {
				if r, ok := nd.reps[v]; ok && now-r.at <= int64(feedbackTTL/time.Microsecond) && len(reps) < simMaxReport {
					reps = append(reps, simRepOf{v, r.fb})
				}
			}
			if t, ok := nd.eg.send(s.rng, now, 100, false); ok {
				s.at(t+int64(s.sc.ReportLagMs*1000), &simEv{kind: evReport, node: nd.parent, peer: at, reps: reps})
			}
		}
	}
	// layers of the children (layersTickLocked: a child silent for layerStale gets every layer)
	own := nd.own
	if at == 0 {
		own = media.PathClean
	}
	for _, k := range nd.kids {
		c := nd.out[k].cl
		aware := c.aware && s.wall(now).Sub(c.reportAt) <= layerStale
		if !aware && c.cap != videolayer.All {
			c.cap, c.upWait = videolayer.All, layerUpFirst
		}
		before := c.cap
		if aware && c.step(own, 2, s.wall(now)) && c.cap < before {
			s.res.LayerCuts++
		}
	}
	if at != 0 {
		return
	}
	before := s.room.sendRate.at
	s.nowUs = now
	s.cm.rateTickLocked(s.room, s.wall(now))
	s.cm.pending = nil
	if s.room.sendRate.at != before {
		if r := s.room.sendRate.kbps; r > 0 {
			s.kbps = r
		}
		share := s.room.fec[simStream].share()
		s.res.ShareMax = max(s.res.ShareMax, share)
		if s.sc.ReleaseAtS > 0 && s.res.RecoverSentS < 0 && float64(now)/1e6 >= s.sc.ReleaseAtS && s.kbps*(1+share) >= 0.95*float64(s.sc.PresetKbps) {
			s.res.RecoverSentS = float64(now)/1e6 - s.sc.ReleaseAtS
		}
		s.res.Rates = append(s.res.Rates, s.kbps)
		s.res.RateT = append(s.res.RateT, float64(now)/1e6)
		if float64(now)/1e6 >= s.sc.LimitedFromS {
			over, limited := false, false
			for _, nd := range s.nodes {
				if r := nd.eg.cfg.RateKbps; r > 0 && len(nd.kids) > 0 {
					limited = true
					over = over || s.kbps*float64(len(nd.kids)) > r
				}
			}
			if limited {
				s.limN++
				if over {
					s.overN++
				}
			}
		}
		if s.sc.ReleaseAtS > 0 && s.res.RecoverRateS < 0 && float64(now)/1e6 >= s.sc.ReleaseAtS && s.kbps >= 0.95*float64(s.sc.PresetKbps) {
			s.res.RecoverRateS = float64(now)/1e6 - s.sc.ReleaseAtS
		}
	}
}

// lies says whether a viewer's own report now is a lie (simScenario.Hostile).
func (s *simRun) lies(at int, now int64) bool {
	if !slices.Contains(s.sc.Hostile, at) || float64(now)/1e6 < s.sc.HostileFromS ||
		s.sc.HostileUntilS > 0 && float64(now)/1e6 >= s.sc.HostileUntilS {
		return false
	}
	nd := s.nodes[at]
	nd.fbN++
	return nd.fbN%max(s.sc.HostileEvery, 1) == 0
}

// subtree lists the nodes below one, in order.
func (s *simRun) subtree(at int) []int {
	var out []int
	for _, k := range s.nodes[at].kids {
		out = append(out, k)
		out = append(out, s.subtree(k)...)
	}
	return out
}

// reportIn takes a child's report: a relay keeps it for its own report, the broadcaster hands it to
// the rate control as noteFeedbackLocked does; the child's own grade goes to its layers.
func (s *simRun) reportIn(now int64, at, child int, reps []simRepOf) {
	nd := s.nodes[at]
	for _, r := range reps {
		if r.viewer == child {
			nd.out[child].cl.note(min(r.fb.Level, media.PathFlood), true, s.wall(now))
		}
		if at != 0 {
			nd.reps[r.viewer] = simRep{r.fb, now}
			continue
		}
		fb := s.room.feedback[simStream]
		if fb == nil {
			fb = map[types.PeerID]viewerReport{}
			s.room.feedback[simStream] = fb
		}
		id := s.ids[r.viewer]
		fb[id] = viewerReport{fb: r.fb, viewer: id, at: s.wall(now)}
	}
}

// finish turns what the viewers counted into the judge's figures.
func (s *simRun) finish(end int64) {
	fps := float64(s.sc.Fps)
	s.res.FpsMedian, s.res.FpsMin = math.Inf(1), math.MaxInt
	s.res.FpsOthers = math.Inf(1)
	recover := -1.0
	for _, nd := range s.nodes[1:] {
		s.res.Freezes += nd.freezes
		s.res.Freezes1s += nd.freezes1s
		s.res.FreezeMaxMs = max(s.res.FreezeMaxMs, int(nd.freezeMax/1000))
		if nd.firstDone == 0 {
			s.res.FpsMedian, s.res.FpsMin = 0, 0
			continue
		}
		var secs []float64
		for sec := (nd.firstDone + simWarmUs) / 1_000_000; sec < end/1_000_000; sec++ {
			c := nd.perSec[sec]
			secs = append(secs, float64(c))
			s.res.FpsMin = min(s.res.FpsMin, c)
		}
		if len(secs) > 0 {
			slices.Sort(secs)
			s.res.FpsMedian = min(s.res.FpsMedian, secs[len(secs)/2])
			if nd.in == nil {
				s.res.FpsOthers = min(s.res.FpsOthers, secs[len(secs)/2])
			}
		}
		if s.sc.ReleaseAtS > 0 && recover != -2 {
			rel := int64(s.sc.ReleaseAtS)
			r := -2.0
			for sec := rel; sec < end/1_000_000; sec++ {
				if float64(nd.perSec[sec]) >= 0.95*fps {
					r = float64(sec - rel)
					break
				}
			}
			if r == -2 {
				recover = -2
			} else {
				recover = max(recover, r)
			}
		}
	}
	if recover >= 0 {
		s.res.RecoverFpsS = recover
	}
	if math.IsInf(s.res.FpsMedian, 1) {
		s.res.FpsMedian = 0
	}
	if math.IsInf(s.res.FpsOthers, 1) {
		s.res.FpsOthers = 0
	}
	// the saw by the wire: seconds under a limit whose offered bytes were above it
	var over, lim int
	for sec := int(s.sc.LimitedFromS); sec < len(s.res.WireOffer)-1; sec++ {
		if c := s.res.CapKbps[sec]; c > 0 && (s.sc.ReleaseAtS == 0 || float64(sec+1) <= s.sc.ReleaseAtS) {
			lim++
			if s.res.WireOffer[sec] > c {
				over++
			}
		}
	}
	if lim > 0 {
		s.res.OverCapWire = float64(over) / float64(lim)
	}
	if s.res.FpsMin == math.MaxInt {
		s.res.FpsMin = 0
	}
	// the rate: last 10 s, and the lowest after the first 10 s (two ticks a second)
	if n := len(s.res.Rates); n > 0 {
		tail := slices.Clone(s.res.Rates[max(0, n-20):])
		slices.Sort(tail)
		s.res.FinalKbps = tail[len(tail)/2]
		s.res.MinKbps = math.Inf(1)
		for _, r := range s.res.Rates[min(20, n-1):] {
			s.res.MinKbps = min(s.res.MinKbps, r)
		}
	}
	if s.limN > 0 {
		s.res.OverCap = float64(s.overN) / float64(s.limN)
	}
}

// ---------------------------------------------------------------- the rig

// simRig is a broadcaster's call manager in a room of its own, for its rate control.
type simRig struct{ cm *CallManager }

func newSimRig(t *testing.T) *simRig {
	t.Helper()
	nodes, _ := newRoom(t, newMesh(), 1)
	cm := nodes[0].cm
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if cm.activeRoom == nil || cm.activeRoom.Bridge == nil || cm.activeRoom.Dispatcher == nil {
		t.Fatal("the simulator's room has no bridge or dispatcher")
	}
	return &simRig{cm: cm}
}
