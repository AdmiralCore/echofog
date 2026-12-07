package node

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/logging"
	"github.com/stretchr/testify/require"
)

// What stops the node writes down how long each step took, the node's own among them: the log has to still be there.
func TestStopKeepingTheLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	prev := slog.Default()
	t.Cleanup(func() { logging.Close(); slog.SetDefault(prev) })
	n := newModeNode(t, config.ProtocolV2)
	logging.Setup(logging.Options{FilePath: path}) // after the node, which sets the log up for itself
	require.NoError(t, n.Start())
	n.StopKeepingLog()
	slog.Info("after the stop")
	written, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(written), "after the stop")
}
