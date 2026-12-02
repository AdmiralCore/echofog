package nativecap

import "time"

// stepTiming counts, over one second, how long the steps of a send take (convert and flush, the encoder's
// EncodePicture) and how much of the second the send itself keeps the stream's loop busy (CAPTURE-FIX-3 item 1).
// It is written by the stream's loop only. Roll gives the last full second's figures and starts the next one.
type stepTiming struct {
	start time.Time
	conv  stepSum
	enc   stepSum
	busy  time.Duration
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

// Roll returns the figures of the second that ended at now (when a second has passed since the last roll) and
// starts the next one; before that it returns false and keeps counting.
func (t *stepTiming) Roll(now time.Time) (StepStats, bool) {
	if t.start.IsZero() {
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
	t.start = now
	t.conv = stepSum{}
	t.enc = stepSum{}
	t.busy = 0
	return out, true
}
