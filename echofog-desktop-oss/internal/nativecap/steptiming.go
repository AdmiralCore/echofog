package nativecap

import (
	"slices"
	"sync"
	"time"
)

// stepTiming counts, over one second, how long the steps of a send take (convert and flush, the encoder's
// EncodePicture) and how much of the second the send itself keeps the stream's loop busy (CAPTURE-FIX-3 item 1).
// The steps are written by the stream's loop only, the frames coming out (addOut) by the encoder's goroutine. Roll gives the last full second's figures and starts the next one.
type stepTiming struct {
	start time.Time
	conv  stepSum
	enc   stepSum
	busy  time.Duration

	outMu sync.Mutex
	out   outSum
}

// outSum is what the frames that came out of the encoder in a second took (E30-ENC-LAT-1).
type outSum struct {
	ready []time.Duration // submitted to ready, of the encoders that say when
	taken time.Duration   // submitted to taken, the largest
	depth int             // frames inside the encoder as one went in, the most
}

type stepSum struct {
	sum, max time.Duration
	n        int
}

func (s *stepSum) add(d time.Duration) {
	s.sum += d
	s.n++
	if d > s.max {
		s.max = d
	}
}

// StepStats is one second's step figures: averages and maxima in milliseconds, the loop's busy share in percent.
type StepStats struct {
	ConvertAvgMs float64 `json:"convertAvgMs"`
	ConvertMaxMs float64 `json:"convertMaxMs"`
	EncodeAvgMs  float64 `json:"encodeAvgMs"`
	EncodeMaxMs  float64 `json:"encodeMaxMs"`
	LoopBusyPct  float64 `json:"loopBusyPct"`
	Sends        int     `json:"sends"`
	// the frames that came out in the second (E30-ENC-LAT-1); absent when not measured
	ReadyP95Ms float64 `json:"readyP95Ms,omitempty"` // submitted to the encoder saying it is done; an asynchronous encoder only
	ReadyMaxMs float64 `json:"readyMaxMs,omitempty"`
	TakenMaxMs float64 `json:"takenMaxMs,omitempty"` // submitted to the bits taken out
	DepthMax   int     `json:"depthMax,omitempty"`   // frames inside the encoder right after one went in
}

func (s *stepSum) avgMs() float64 {
	if s.n == 0 {
		return 0
	}
	return float64(s.sum) / float64(s.n) / float64(time.Millisecond)
}

func (s *stepSum) maxMs() float64 { return float64(s.max) / float64(time.Millisecond) }

// addConvert records a convert and flush; addEncode records an EncodePicture; addBusy the time a send held the loop.
func (t *stepTiming) addConvert(d time.Duration) { t.conv.add(d) }
func (t *stepTiming) addEncode(d time.Duration)  { t.enc.add(d) }
func (t *stepTiming) addBusy(d time.Duration)    { t.busy += d }

// addOut records a frame that came out: ready is 0 when the encoder does not say.
func (t *stepTiming) addOut(ready, taken time.Duration, depth int) {
	t.outMu.Lock()
	defer t.outMu.Unlock()
	if ready > 0 {
		t.out.ready = append(t.out.ready, ready)
	}
	t.out.taken = max(t.out.taken, taken)
	t.out.depth = max(t.out.depth, depth)
}

// takeOut puts the frames of the second into out and starts the next one.
func (t *stepTiming) takeOut(out *StepStats) {
	t.outMu.Lock()
	o := t.out
	t.out = outSum{}
	t.outMu.Unlock()
	if n := len(o.ready); n > 0 {
		slices.Sort(o.ready)
		out.ReadyP95Ms = float64(o.ready[min(n*95/100, n-1)]) / float64(time.Millisecond)
		out.ReadyMaxMs = float64(o.ready[n-1]) / float64(time.Millisecond)
	}
	out.TakenMaxMs = float64(o.taken) / float64(time.Millisecond)
	out.DepthMax = o.depth
}

// Roll returns the figures of the second that ended at now (when a second has passed since the last roll) and
// starts the next one; before that it returns false and keeps counting.
func (t *stepTiming) Roll(now time.Time) (StepStats, bool) {
	if t.start.IsZero() {
		t.takeOut(&StepStats{}) // what came out before the count started
		t.start = now
		return StepStats{}, false
	}
	span := now.Sub(t.start)
	if span < time.Second {
		return StepStats{}, false
	}
	out := StepStats{
		ConvertAvgMs: t.conv.avgMs(),
		ConvertMaxMs: t.conv.maxMs(),
		EncodeAvgMs:  t.enc.avgMs(),
		EncodeMaxMs:  t.enc.maxMs(),
		LoopBusyPct:  100 * float64(t.busy) / float64(span),
		Sends:        t.enc.n,
	}
	t.takeOut(&out)
	t.start = now
	t.conv = stepSum{}
	t.enc = stepSum{}
	t.busy = 0
	return out, true
}
