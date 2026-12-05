package servernode_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/servernode"
)

// server.json "relay": the operator sets how many circuits the relay carries for one session and in
// all; without it the server keeps the anchor's numbers.
func TestTheRelayLimitsComeFromServerJSON(t *testing.T) {
	for _, c := range []struct {
		name              string
		relay             string
		perSession, total int
	}{
		{"the defaults", "", 256, 2048},
		{"set by the operator", `{"per_session":300,"total":4000}`, 300, 4000},
	} {
		dir, _ := profile(t, false)
		if c.relay != "" {
			path := filepath.Join(dir, "server.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := servernode.ParseConfig(raw)
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]json.RawMessage
			clean, err := json.Marshal(cfg)
			if err == nil {
				err = json.Unmarshal(clean, &m)
			}
			if err != nil {
				t.Fatal(err)
			}
			m["relay"] = json.RawMessage(c.relay)
			out, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, out, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		srv, _ := startServer(t, dir)
		perSession, total := servernode.RelayCircuitLimits(srv)
		if perSession != c.perSession || total != c.total {
			t.Errorf("%s: %d per session and %d in all, want %d and %d", c.name, perSession, total, c.perSession, c.total)
		}
	}
}
