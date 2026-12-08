package node

import (
	"log/slog"
	"time"
)

// slowStop is the whole of a stop above which its steps are a warning.
const slowStop = 3 * time.Second

// StopSteps times the parts of a stop, so that a slow one says in the journal which part it was. The
// names of the steps are all it records.
type StopSteps struct {
	began, last time.Time
	attrs       []any
}

// NewStopSteps starts the clock of a stop.
func NewStopSteps() *StopSteps { return NewStopStepsAt(time.Now()) }

// NewStopStepsAt starts it at a given time.
func NewStopStepsAt(began time.Time) *StopSteps { return &StopSteps{began: began, last: began} }

// Done ends the step that began when the previous one ended.
func (s *StopSteps) Done(name string) {
	now := time.Now()
	s.attrs = append(s.attrs, name+"_ms", now.Sub(s.last).Milliseconds())
	s.last = now
}

// Log writes the total and the steps.
func (s *StopSteps) Log(log *slog.Logger, msg string) {
	if log == nil {
		return
	}
	total := time.Since(s.began)
	attrs := append([]any{"total_ms", total.Milliseconds()}, s.attrs...)
	if total > slowStop {
		log.Warn(msg, attrs...)
		return
	}
	log.Info(msg, attrs...)
}
