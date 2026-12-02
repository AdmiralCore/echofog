package nativecap

import "time"

// qpTiming counts the quantiser the encoder reports for each frame over one second (PIC-M-1). qp 0 means the
// encoder did not say (Media Foundation's does not) and is not counted.
type qpTiming struct {
	start  time.Time
	sum, n int
	max    int
}

// add counts a frame's average QP at now. When a second has passed since the window began, it returns the figures
// of that window (rolled true) and starts the next one with this frame.
func (q *qpTiming) add(now time.Time, qp int) (avg float64, max int, rolled bool) {
	if qp <= 0 {
		return 0, 0, false
	}
	if !q.start.IsZero() && now.Sub(q.start) >= time.Second {
		if q.n > 0 {
			avg, max, rolled = float64(q.sum)/float64(q.n), q.max, true
		}
		*q = qpTiming{}
	}
	if q.start.IsZero() {
		q.start = now
	}
	q.sum += qp
	q.n++
	if qp > q.max {
		q.max = qp
	}
	return avg, max, rolled
}
