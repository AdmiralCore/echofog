package bootstrap_test

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
)

// FuzzLinkLine: the entry line of a link is unsigned input; whatever is accepted is short, printable
// and names the device that must answer.
func FuzzLinkLine(f *testing.F) {
	key := strings.Repeat("02", 32)
	f.Add("noise3://203.0.113.7:4430?mask=" + key + "&device=" + key)
	f.Add("reality2-quic://node.example.com:443?mask=" + key + "&sni=cover.example.com&device=" + key)
	f.Add("noise3://[::ffff:127.0.0.1]:1?mask=" + key + "&device=" + key)
	f.Add("echofog://join?v=2&card=AA")
	f.Fuzz(func(t *testing.T, line string) {
		e, err := bootstrap.LinkLine(line)
		if err != nil {
			return
		}
		if len(e.Line) > bootstrap.LinkLineMax || !strings.Contains(e.Line, "device=") {
			t.Fatalf("accepted %q", e.Line)
		}
		for i := 0; i < len(e.Line); i++ {
			if e.Line[i] < 0x20 || e.Line[i] > 0x7e {
				t.Fatalf("accepted unprintable %q", e.Line)
			}
		}
	})
}
