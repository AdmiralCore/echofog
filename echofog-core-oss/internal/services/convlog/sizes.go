package convlog

import (
	"fmt"
	"log/slog"
)

// ErrTooBig is an event that no message of the transport can carry.
var ErrTooBig = fmt.Errorf("%w: the event does not fit a message", ErrBadBody)

type sizeLimits struct {
	// sync says whether a serialised Sync of n bytes travels, event whether an event of n bytes
	// travels alone; nil: the log's own page bound, and any event.
	sync, event func(n int) bool
}

// SetSizeLimits tells the log what its transport carries in one message: a serialised Sync of n
// bytes, and an event of n bytes on its own. The pages of a comparison are then filled up to that,
// and an event that could not travel is not written. It limits what is written here, never what is
// taken from others: every member reaches the same verdict about an event.
func (l *Log) SetSizeLimits(sync, event func(n int) bool) {
	l.limits.Store(sizeLimits{sync: sync, event: event})
}

// Oversize counts the events the transport cannot carry: those refused when they were written, and
// each time a comparison had to leave one out.
func (l *Log) Oversize() uint64 { return l.oversize.Load() }

func (l *Log) sizes() sizeLimits {
	s, _ := l.limits.Load().(sizeLimits)
	return s
}

// writable says whether an event of conversation c may be written: it travels on its own and as a
// page of a comparison.
func (l *Log) writable(c Conv, raw []byte) bool {
	s := l.sizes()
	if s.event != nil && !s.event(len(raw)) {
		return false
	}
	return s.sync == nil || fitsPage(s.sync, eventBytes(len(raw)))
}

// oversized notes an event that cannot travel.
func (l *Log) oversized(c Conv, raw []byte, what string) {
	l.oversize.Add(1)
	var kind uint32
	if e, _, err := Decode(raw); err == nil {
		kind = e.Kind
	}
	slog.Warn("convlog: "+what, "conv", c.ID.String()[:8], "event_kind", kind, "bytes", len(raw))
}
