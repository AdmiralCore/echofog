package node

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

func TestASessionEndIsGivenOneOfFiveReasons(t *testing.T) {
	t.Parallel()
	quiet := &mux.PathNote{Failing: true, Trigger: "no-pong", Threshold: time.Second, RTT: 80 * time.Millisecond}
	for name, c := range map[string]struct {
		err  error
		t    sessionTrace
		want string
	}{
		"our threshold": {&mux.GoAwayError{}, sessionTrace{closer: "repair", quiet: quiet}, "path-threshold"},
		"keepalive":     {mux.ErrNoPath, sessionTrace{lastPath: "silent", lastBy: "network"}, "keepalive-lost"},
		"network":       {mux.ErrNoPath, sessionTrace{lastPath: "carrier-reset", lastBy: "network"}, "network"},
		"the peer":      {&mux.GoAwayError{Remote: true}, sessionTrace{}, "peer"},
		"us, repairing": {&mux.GoAwayError{}, sessionTrace{closer: "repair"}, "local"},
		"us, replaced":  {&mux.GoAwayError{Reason: "replaced by the peer"}, sessionTrace{}, "local"},
		"us, no reason": {mux.ErrSessionClosed, sessionTrace{}, "local"},
	} {
		if got := sessionWhy(c.err, c.t); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestAPathDeclaredNotAnsweringIsWrittenWithRTTAndThreshold(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	sid := [16]byte{1}
	r := &Runtime{log: slog.New(slog.NewTextHandler(&out, nil)), traces: map[[16]byte]*sessionTrace{sid: {number: 7, opened: time.Now()}}}
	r.tracePathNote(mux.PathNote{SID: sid, Failing: true, Trigger: "no-pong", Threshold: time.Second, RTT: 80 * time.Millisecond, Silent: 1200 * time.Millisecond})
	r.tracePathNote(mux.PathNote{SID: sid, After: 300 * time.Millisecond})
	for _, want := range []string{`msg="node: session path quiet"`, "session=7", "trigger=no-pong", "rtt_ms=80", "threshold_ms=1000", "silent_ms=1200",
		`msg="node: session path answers again"`, "after_ms=300"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in:\n%s", want, out.String())
		}
	}
}
