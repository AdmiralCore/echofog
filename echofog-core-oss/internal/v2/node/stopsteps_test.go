package node_test

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// A stop writes how long each part of it took, louder when the whole was slow.
func TestStopStepsGoToTheJournal(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))

	s := node.NewStopSteps()
	s.Done("calls")
	s.Done("store")
	s.Log(log, "stopped")
	require.Contains(t, out.String(), "level=INFO msg=stopped total_ms=")
	require.Contains(t, out.String(), "calls_ms=")
	require.Contains(t, out.String(), "store_ms=")

	out.Reset()
	slow := node.NewStopStepsAt(time.Now().Add(-time.Minute))
	slow.Done("sessions")
	slow.Log(log, "stopped")
	require.Contains(t, out.String(), "level=WARN")
	require.Contains(t, out.String(), "sessions_ms=6")
}
