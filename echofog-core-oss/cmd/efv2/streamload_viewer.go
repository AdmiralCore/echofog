package main

import (
	"math"
	"sort"
	"sync"
	"time"

	"github.com/pion/rtp"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// slViewer counts what a viewer sees of a stream: it takes the units the dispatcher delivers (the
// call manager's OnMedia tap, which is where the bridge's input is too) and rebuilds frames from them.
type slViewer struct {
	mu      sync.Mutex
	streams map[string]*slViewStream
	slow    time.Duration // the self-check's bad node: every unit takes this long to read
	freezeC func(stream string, gap time.Duration)
}

type slViewStream struct {
	id        string
	nominal   time.Duration // frame interval at the source fps
	watchedAt time.Time
	firstAt   time.Time
	lastDone  time.Time
	seenPkt   bool
	lastSeq   uint16

	cur       uint32 // RTP timestamp of the frame being collected
	curOpen   bool
	curDamage bool
	curStamp  slStamp
	curHas    bool
	curBytes  int

	frames, damaged, bytes uint64
	pktGaps                uint64 // packets missing from the delivered sequence (loss after NACK and FEC)
	noStamp                uint64
	freezes                int
	freezeEv               [][2]int64
	freezeTime             time.Duration
	longestFreeze          time.Duration
	intervals              []float64 // ms
	latencies              []float64 // ms
	perSec                 map[int64]int
	firstFrame, lastFrame  uint32
	haveFrameNo            bool
	maxFrameNo             uint32
	keyframes              uint64
	over2, over4           uint64         // intervals over 2x and 4x the nominal frame interval
	late                   uint64         // packets that came after a newer one (reordered or recovered)
	spans                  [][2]time.Time // [watched at, stopped at (zero while open)]
	gapLog                 [][4]int64     // [ms since first packet, first missing seq, missing, frame stamp of the packet after]; the first 400
	firstPktAt             time.Time
}

func newSLViewer(slow time.Duration) *slViewer {
	return &slViewer{streams: map[string]*slViewStream{}, slow: slow}
}

func (v *slViewer) stream(id string, nominal time.Duration) *slViewStream {
	s := v.streams[id]
	if s == nil {
		s = &slViewStream{id: id, nominal: nominal, perSec: map[int64]int{}}
		v.streams[id] = s
	}
	return s
}

// watch notes that this node asked for the stream now (the clock of the time to the first frame).
func (v *slViewer) watch(id string, nominal time.Duration, at time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.stream(id, nominal)
	s.watchedAt = at
	s.firstAt = time.Time{}
	s.lastDone, s.seenPkt, s.curOpen = time.Time{}, false, false // a new watch: no gap spans the pause
	s.spans = append(s.spans, [2]time.Time{at, {}})
}

// unwatch notes that this node stopped watching the stream: the time until the next watch is not a freeze.
func (v *slViewer) unwatch(id string, at time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.streams[id]
	if s == nil {
		return
	}
	if n := len(s.spans); n > 0 && s.spans[n-1][1].IsZero() {
		s.spans[n-1][1] = at
	}
	s.lastDone, s.seenPkt, s.curOpen = time.Time{}, false, false
}

// onMedia is the OnMedia tap.
func (v *slViewer) onMedia(p *media.MediaPacket) {
	if v.slow > 0 {
		time.Sleep(v.slow)
	}
	if p.Kind != media.FrameVideo {
		return
	}
	now := time.Now()
	var pkt rtp.Packet
	if err := pkt.Unmarshal(p.Payload); err != nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.streams[p.StreamID]
	if s == nil {
		s = v.stream(p.StreamID, 0)
	}
	if s.firstPktAt.IsZero() {
		s.firstPktAt = now
	}
	if s.seenPkt && pkt.SequenceNumber != s.lastSeq+1 {
		if fwd := pkt.SequenceNumber - s.lastSeq; fwd < 0x8000 { // ahead: the packets between are missing
			miss := fwd - 1
			s.pktGaps += uint64(miss)
			s.curDamage = true
			if len(s.gapLog) < 400 {
				fr := int64(-1)
				if st, ok := parseStamp(pkt.Payload); ok {
					fr = int64(st.Frame)
				}
				s.gapLog = append(s.gapLog, [4]int64{now.Sub(s.firstPktAt).Milliseconds(), int64(s.lastSeq + 1), int64(miss), fr})
			}
		} else { // behind: a late packet; it fills a gap counted before, and the newest seq stays
			s.late++
			s.bytes += uint64(len(p.Payload))
			return
		}
	}
	s.seenPkt, s.lastSeq = true, pkt.SequenceNumber
	s.bytes += uint64(len(p.Payload))
	if !s.curOpen || pkt.Timestamp != s.cur {
		if s.curOpen { // the marker packet of the last frame never came
			s.curDamage = true
			s.finishLocked(now, false)
		}
		s.cur, s.curOpen, s.curHas, s.curBytes = pkt.Timestamp, true, false, 0
	}
	s.curBytes += len(p.Payload)
	if !s.curHas {
		if st, ok := parseStamp(pkt.Payload); ok {
			s.curStamp, s.curHas = st, true
		}
	}
	if pkt.Marker {
		s.finishLocked(now, true)
	}
}

func (s *slViewStream) finishLocked(now time.Time, complete bool) {
	s.curOpen = false
	damaged := s.curDamage || !complete
	s.curDamage = false
	if !complete {
		return
	}
	if s.firstAt.IsZero() {
		s.firstAt = now
	}
	s.frames++
	if damaged {
		s.damaged++
	}
	s.perSec[now.Unix()]++
	if !s.lastDone.IsZero() {
		gap := now.Sub(s.lastDone)
		s.intervals = append(s.intervals, float64(gap)/float64(time.Millisecond))
		if gap > 200*time.Millisecond {
			s.freezes++
			s.freezeEv = append(s.freezeEv, [2]int64{s.lastDone.UnixMilli(), gap.Milliseconds()})
			s.freezeTime += gap
			if gap > s.longestFreeze {
				s.longestFreeze = gap
			}
		}
	}
	s.lastDone = now
	if s.curHas {
		s.latencies = append(s.latencies, float64(now.UnixNano()-s.curStamp.NS)/1e6)
		if !s.haveFrameNo || s.curStamp.Frame > s.maxFrameNo {
			s.maxFrameNo = s.curStamp.Frame
		}
		if !s.haveFrameNo {
			s.firstFrame = s.curStamp.Frame
		}
		s.haveFrameNo = true
	} else {
		s.noStamp++
	}
}

// slStreamResult is what one stream gave a viewer.
type slStreamResult struct {
	Stream       string     `json:"stream"`
	Frames       uint64     `json:"frames"`
	DamagedFrame uint64     `json:"damaged_frames"`
	Bytes        uint64     `json:"bytes"`
	FPSMedian    float64    `json:"fps_median"`
	FPSMean      float64    `json:"fps_mean"`
	FPSMin       float64    `json:"fps_min"`
	IntervalP50  float64    `json:"interval_p50_ms"`
	IntervalP95  float64    `json:"interval_p95_ms"`
	IntervalP99  float64    `json:"interval_p99_ms"`
	Freezes      int        `json:"freezes"`
	FreezeTimeMS float64    `json:"freeze_total_ms"`
	FreezeMaxMS  float64    `json:"freeze_max_ms"`
	LatP50       float64    `json:"latency_p50_ms"`
	LatP95       float64    `json:"latency_p95_ms"`
	LatP99       float64    `json:"latency_p99_ms"`
	PacketGaps   uint64     `json:"packets_missing_after_recovery"`
	FirstFrameMS float64    `json:"time_to_first_frame_ms"`
	MissingSpan  int64      `json:"frames_missing_in_span"` // sender frames between the first and last seen, never completed here
	NoStamp      uint64     `json:"frames_without_stamp"`
	FirstAtMS    int64      `json:"first_frame_unix_ms"`
	FreezeEv     [][2]int64 `json:"freeze_events"`           // [start unix ms, gap ms] of every gap over 200 ms
	Timeline     [][2]int64 `json:"timeline_frames_per_sec"` // [unix second, frames completed]
	Over2        uint64     `json:"intervals_over_2x"`
	Over4        uint64     `json:"intervals_over_4x"`
	GapLog       [][4]int64 `json:"gap_log"` // the first gaps of the delivered sequence: [ms, first seq, missing, stamp of the next frame start or -1]
}

func pct(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	return sorted[max(0, min(i, len(sorted)-1))]
}

// result computes the figures of a stream over the frames from warmup seconds after its first frame.
func (v *slViewer) result(id string, warmup time.Duration) (slStreamResult, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.streams[id]
	if s == nil || s.frames == 0 {
		return slStreamResult{Stream: id}, false
	}
	r := slStreamResult{Stream: id, Frames: s.frames, DamagedFrame: s.damaged, Bytes: s.bytes, PacketGaps: s.pktGaps,
		Freezes: s.freezes, FreezeTimeMS: float64(s.freezeTime) / 1e6, FreezeMaxMS: float64(s.longestFreeze) / 1e6, NoStamp: s.noStamp}
	r.FirstAtMS = s.firstAt.UnixMilli()
	r.FreezeEv = append([][2]int64{}, s.freezeEv...)
	r.GapLog = append([][4]int64{}, s.gapLog...)
	r.Over2, r.Over4 = s.over2, s.over4
	if !s.watchedAt.IsZero() && !s.firstAt.IsZero() {
		r.FirstFrameMS = float64(s.firstAt.Sub(s.watchedAt)) / 1e6
	}
	iv := append([]float64(nil), s.intervals...)
	sort.Float64s(iv)
	r.IntervalP50, r.IntervalP95, r.IntervalP99 = pct(iv, .5), pct(iv, .95), pct(iv, .99)
	la := append([]float64(nil), s.latencies...)
	sort.Float64s(la)
	r.LatP50, r.LatP95, r.LatP99 = pct(la, .5), pct(la, .95), pct(la, .99)
	// fps per whole second, the first and the last (partial) seconds left out
	var secs []int64
	for k := range s.perSec {
		secs = append(secs, k)
	}
	sort.Slice(secs, func(i, j int) bool { return secs[i] < secs[j] })
	var fp []float64
	if len(secs) > 2 {
		from := s.firstAt.Unix() + int64(warmup/time.Second) + 1
		inSpan := func(k int64) bool { // a second wholly inside a watch, past its own warm-up
			if len(s.spans) <= 1 {
				return true // one continuous watch: the plain rule
			}
			for _, sp := range s.spans {
				a := sp[0].Unix() + int64(warmup/time.Second) + 1
				b := int64(1 << 62)
				if !sp[1].IsZero() {
					b = sp[1].Unix() - 1
				}
				if k >= a && k <= b {
					return true
				}
			}
			return false
		}
		for _, k := range secs[1 : len(secs)-1] {
			if (len(s.spans) > 1 || k >= from) && inSpan(k) {
				fp = append(fp, float64(s.perSec[k]))
			}
		}
	}
	for _, k := range secs {
		r.Timeline = append(r.Timeline, [2]int64{k, int64(s.perSec[k])})
	}
	if len(fp) > 0 {
		var sum float64
		for _, f := range fp {
			sum += f
		}
		r.FPSMean = sum / float64(len(fp))
		sort.Float64s(fp)
		r.FPSMedian, r.FPSMin = pct(fp, .5), fp[0]
	}
	if s.haveFrameNo {
		r.MissingSpan = int64(s.maxFrameNo-s.firstFrame) + 1 - int64(len(s.latencies))
	}
	return r, true
}

// last returns the frames counted so far and the time of the last one, for the per-second metrics.
func (v *slViewer) snapshot() map[string][3]float64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string][3]float64, len(v.streams))
	for id, s := range v.streams {
		var since float64
		if !s.lastDone.IsZero() {
			since = float64(time.Since(s.lastDone)) / float64(time.Millisecond)
		}
		out[id] = [3]float64{float64(s.frames), float64(s.pktGaps), since}
	}
	return out
}
