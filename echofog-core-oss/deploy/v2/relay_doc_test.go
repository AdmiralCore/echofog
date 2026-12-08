package v2deploy

import (
	"regexp"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/servernode"
)

// The "relay" key as the guides print it is read by the server's own parser and names the numbers
// of an anchor.
func TestVPSGuidesRelayLimitsParse(t *testing.T) {
	key := regexp.MustCompile("(?s)```json\n(\"relay\":.*?)\n```")
	for _, file := range []string{"deploy-vps-v2.md", "deploy-vps-v2.ru.md"} {
		m := key.FindStringSubmatch(strings.ReplaceAll(read(t, "..", "..", "..", "docs", file), "\r\n", "\n"))
		if m == nil {
			t.Fatalf("%s: no relay key", file)
		}
		cfg, err := servernode.ParseConfig([]byte(`{"version":1,"listen":[{"suite":"noise3","bind":"0.0.0.0:443","advertise":"203.0.113.10"}],` + m[1] + `}`))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if r := cfg.Relay; r == nil || r.PerSession != 256 || r.Total != 2048 {
			t.Fatalf("%s: %+v", file, r)
		}
	}
}
