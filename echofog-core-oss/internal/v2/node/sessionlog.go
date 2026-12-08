package node

import (
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// The journal of sessions: when one opens and ends, when a path stops answering or is lost, why
// and by whom. A session is named by a local number only. No address, device, session ID, error
// text or peer's free text gets in: any of them may hold what the journal must not.

// sessionTrace is what the journal remembers of a live session.
type sessionTrace struct {
	number           uint64
	opened           time.Time
	lastPath, lastBy string        // the class of the last path lost, and who ended it
	closer           string        // the part of this node that closes the session, when it says so
	quiet            *mux.PathNote // the last path declared not answering that has not answered since
}

func (r *Runtime) traceOpen(s *mux.Session) {
	r.pathsMu.Lock()
	if r.traces == nil {
		r.traces = map[[16]byte]*sessionTrace{}
	}
	r.sessionNumber++
	t := &sessionTrace{number: r.sessionNumber, opened: time.Now()}
	r.traces[s.SID()] = t
	r.pathsMu.Unlock()
	r.journal("node: session open", "session", t.number)
}

// traceOf returns a copy of the trace of a session (the zero trace when there is none), after
// change, if any, was applied to it.
func (r *Runtime) traceOf(sid [16]byte, change func(*sessionTrace)) sessionTrace {
	r.pathsMu.Lock()
	defer r.pathsMu.Unlock()
	t := r.traces[sid]
	if t == nil {
		return sessionTrace{}
	}
	if change != nil {
		change(t)
	}
	return *t
}

func (r *Runtime) tracePathFailing(sid [16]byte, kind mux.PathKind) {
	if t := r.traceOf(sid, nil); t.number != 0 {
		// Nothing came back in time while data or a PING was waiting for an answer (keepalive).
		r.journal("node: session path failing", "session", t.number, "kind", pathKindName(kind), "path", "unanswered")
	}
}

func (r *Runtime) tracePathLost(f mux.PathFailure) {
	class, by := pathLossClass(f.Cause)
	t := r.traceOf(f.SID, func(t *sessionTrace) { t.lastPath, t.lastBy = class, by })
	if t.number == 0 {
		return
	}
	attrs := []any{"session", t.number, "kind", pathKindName(f.Kind), "path", class, "by", by}
	var closed *mux.CloseError
	if errors.As(f.Cause, &closed) {
		attrs = append(attrs, "code", closed.Code)
	}
	r.journal("node: session path lost", attrs...)
}

// tracePathNote writes every time our threshold declares a path not answering, with what it was held
// against, and every time such a path answers after all: a threshold that is too short shows as pairs
// of these lines a moment apart.
func (r *Runtime) tracePathNote(n mux.PathNote) {
	t := r.traceOf(n.SID, func(t *sessionTrace) {
		if t.quiet = nil; n.Failing {
			t.quiet = &n
		}
	})
	if t.number == 0 {
		return
	}
	if n.Failing {
		r.journal("node: session path quiet", append([]any{"session", t.number, "kind", pathKindName(n.Kind)}, quietAttrs(n)...)...)
		return
	}
	r.journal("node: session path answers again", "session", t.number, "kind", pathKindName(n.Kind), "after_ms", n.After.Milliseconds(), "rtt_ms", n.RTT.Milliseconds())
}

func quietAttrs(n mux.PathNote) []any {
	return []any{"trigger", n.Trigger, "rtt_ms", n.RTT.Milliseconds(), "threshold_ms", n.Threshold.Milliseconds(), "silent_ms", n.Silent.Milliseconds()}
}

// sessionWhy names the reason a session ended in the words of the journal.
// peer, local (we closed it: a repair, a replacement, a limit, a shutdown), path-threshold (a repair
// after our "not answering" threshold, the path still quiet), keepalive-lost (nothing came for the time
// after which a path is dead) or network (a read or a write failed).
func sessionWhy(err error, t sessionTrace) string {
	var (
		goAway   *mux.GoAwayError
		rejected *mux.RejectError
	)
	ours := errors.As(err, &goAway) && !goAway.Remote
	switch {
	case goAway != nil && goAway.Remote, errors.As(err, &rejected):
		return "peer"
	case ours && strings.HasPrefix(goAway.Reason, "replaced"):
		return "local"
	case t.closer == "repair" && t.quiet != nil:
		return "path-threshold"
	case ours, t.closer != "", errors.Is(err, mux.ErrSessionClosed):
		return "local"
	case t.lastPath == "silent":
		return "keepalive-lost"
	case strings.HasPrefix(t.lastPath, "carrier-"):
		return "network"
	case t.lastBy == "peer":
		return "peer"
	case t.quiet != nil:
		return "path-threshold"
	}
	return "local"
}

// traceCloser notes which part of this node is about to close a session.
func (r *Runtime) traceCloser(sid [16]byte, who string) {
	r.traceOf(sid, func(t *sessionTrace) { t.closer = who })
}

func (r *Runtime) traceEnd(s *mux.Session) {
	err := s.Err()
	r.takeRevocation(err)
	t := r.traceOf(s.SID(), nil)
	r.pathsMu.Lock()
	delete(r.traces, s.SID())
	r.pathsMu.Unlock()
	if t.number == 0 {
		return
	}
	class, by := sessionEndClass(err, t.lastBy)
	attrs := []any{"session", t.number, "class", class, "by", by, "seconds", int64(time.Since(t.opened) / time.Second)}
	var goAway *mux.GoAwayError
	if errors.As(err, &goAway) {
		attrs = append(attrs, "code", goAway.Code)
		if !goAway.Remote && goAway.Reason != "" {
			attrs = append(attrs, "reason", goAway.Reason) // our own constant: "idle", "over limit"
		}
	}
	if t.lastPath != "" {
		attrs = append(attrs, "last_path", t.lastPath)
	}
	if t.closer != "" {
		attrs = append(attrs, "closer", t.closer)
	}
	attrs = append(attrs, "why", sessionWhy(err, t))
	if t.quiet != nil {
		attrs = append(attrs, quietAttrs(*t.quiet)...)
	}
	r.journal("node: session closed", attrs...)
}

func (r *Runtime) journal(msg string, attrs ...any) {
	if r.log != nil {
		r.log.Info(msg, attrs...)
	}
}

func pathKindName(k mux.PathKind) string {
	if k == mux.PathRelay {
		return "relay"
	}
	return "direct"
}

// The Windows numbers of a reset and an aborted connection (WSAECONNRESET, WSAECONNABORTED): the
// socket reports these, not the syscall constants. No other platform uses numbers this high.
const (
	wsaConnAborted = syscall.Errno(10053)
	wsaConnReset   = syscall.Errno(10054)
)

// pathLossClass names why a path was lost and who ended it: this node ("local"), the peer, or
// nobody on either side ("network": silence or a carrier that failed).
func pathLossClass(err error) (class, by string) {
	var (
		closed *mux.CloseError
		errno  syscall.Errno
		ne     net.Error
	)
	switch {
	case errors.Is(err, mux.ErrPathSilent):
		return "silent", "network"
	case errors.Is(err, mux.ErrPathAbandoned):
		if err == mux.ErrPathAbandoned { //nolint:errorlint // the peer's is wrapped with its code
			return "abandoned", "local"
		}
		return "abandoned", "peer"
	case errors.As(err, &closed):
		if closed.Remote {
			return "peer-close", "peer"
		}
		return "close", "local"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "carrier-eof", "network"
	case errors.As(err, &errno) && (errno == syscall.ECONNRESET || errno == syscall.ECONNABORTED ||
		errno == syscall.EPIPE || errno == wsaConnReset || errno == wsaConnAborted):
		return "carrier-reset", "network"
	case errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "carrier-timeout", "network"
	case err == mux.ErrPathFailed: //nolint:errorlint // bare: the carrier ended and said no more
		return "carrier-closed", "network"
	}
	return "carrier-error", "network"
}

// sessionEndClass names why a session ended and who ended it. lastBy is who ended its last path.
func sessionEndClass(err error, lastBy string) (class, by string) {
	var (
		goAway   *mux.GoAwayError
		rejected *mux.RejectError
	)
	switch {
	case errors.As(err, &goAway):
		if goAway.Remote {
			return "goaway", "peer"
		}
		return "goaway", "local"
	case errors.As(err, &rejected):
		return "reject", "peer"
	case errors.Is(err, mux.ErrNoPath):
		if lastBy == "" {
			lastBy = "network"
		}
		return "no-path", lastBy
	case errors.Is(err, mux.ErrSessionClosed):
		return "closed", "local"
	}
	return "error", "local" // this node ended it over a fault it found, a protocol one as a rule
}
