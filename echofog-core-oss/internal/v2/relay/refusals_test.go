package relay

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// The relay's journal tells how many circuits it refused since the line before, by cause, and is
// silent when it refused none.
func TestTheRelayWritesItsRefusalsByCause(t *testing.T) {
	s := NewServer(ServerConfig{})
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	s.LogRefusals(log)
	if out.Len() != 0 {
		t.Fatalf("nothing refused: %s", out.String())
	}
	s.stats.LimitRefused.Add(2)
	s.stats.Refused.Add(5)
	s.stats.TargetFull.Add(3)
	s.LogRefusals(log)
	if line := out.String(); !strings.Contains(line, "relay: refused") || !strings.Contains(line, "limit=2 target_full=3 unavailable=2") {
		t.Fatalf("the line: %s", line)
	}
	out.Reset()
	s.LogRefusals(log)
	if out.Len() != 0 {
		t.Fatalf("told twice: %s", out.String())
	}
}
