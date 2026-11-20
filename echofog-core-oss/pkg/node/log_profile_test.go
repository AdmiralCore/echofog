package node_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/pkg/logging"
	"github.com/echofog/echofog-core/pkg/node"
)

// SEC-REST-1: the name of the profile is not stamped on every log line (it is often a person's name).
func TestNodeLogLinesCarryNoProfileName(t *testing.T) {
	cfg := config.DefaultConfig("")
	cfg.Storage.DatabasePath = t.TempDir() + "/db"
	_ = node.NewNode(context.Background(), cfg, "Marta-private")
	slog.Info("a line after the node was made")
	if dump := logging.Dump(); strings.Contains(dump, "Marta-private") {
		t.Fatalf("the profile name is on the log lines:\n%s", dump)
	}
}
