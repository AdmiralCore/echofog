package node

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/clock"
)

// One line a minute for each peer, however often the punching asks; the status keeps the newest
// reason for a while, and a peer a direct path is tried with leaves it.
func TestTheReasonIsSaidOnceAMinuteForEachPeer(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0)
	clk, err := clock.New(clock.Config{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	r := &Runtime{log: slog.New(slog.NewTextHandler(&buf, nil)), clock: clk}
	one, two := [32]byte{1}, [32]byte{2}
	lines := func() int { return strings.Count(buf.String(), "node: direct path not tried") }

	r.noteNoDirect(one, "own country unknown")
	r.noteNoDirect(two, "own country unknown")
	now = now.Add(noDirectEvery - time.Second)
	r.noteNoDirect(one, "peer is in another country")
	if n := lines(); n != 2 {
		t.Fatalf("%d lines within a minute for two peers, want 2:\n%s", n, &buf)
	}
	if s := r.directSkipped(); len(s) != 2 || s[0] != (DirectSkip{"own country unknown", 1}) || s[1] != (DirectSkip{"peer is in another country", 1}) {
		t.Fatalf("status %+v", s)
	}
	r.forgetNoDirect(two)
	r.noteNoDirect(two, "own country unknown") // a path that comes and goes does not talk more often
	now = now.Add(time.Second)
	r.noteNoDirect(one, "peer is in another country")
	if n := lines(); n != 3 {
		t.Fatalf("%d lines after a minute, want 3:\n%s", n, &buf)
	}
	r.forgetNoDirect(two)
	now = now.Add(noDirectKept)
	if s := r.directSkipped(); len(s) != 0 {
		t.Fatalf("an old reason stayed: %+v", s)
	}
}
