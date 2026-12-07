package entrymem

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func open(raw []byte) *Memory {
	return Open(kv{string(recordKey): raw}, func() time.Time { return start })
}

// A record that cannot be read costs what it holds, not the start, and is said once in the journal.
func TestADamagedRecordIsIgnoredAndSaid(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	for _, raw := range [][]byte{[]byte(`[{"d":`), []byte(`[{"d":"AAAA"}]`), bytes.Repeat([]byte{' '}, maxRecord+1)} {
		out.Reset()
		if n := open(raw).List(); len(n) != 0 {
			t.Fatalf("%d nodes", len(n))
		}
		if !strings.Contains(out.String(), "entry memory") {
			t.Fatalf("nothing in the journal for %.20q", raw)
		}
	}
	out.Reset()
	Open(kv{}, time.Now)
	if out.Len() != 0 {
		t.Fatalf("a profile with no record: %s", out.String())
	}
}

func TestANodeReadsNoMoreAddressesThanAreKept(t *testing.T) {
	raw, err := json.Marshal([]node{{Device: make([]byte, 32), Lines: []string{"a", "b", "c", "d"}, LastOK: start.Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(open(raw).Lines()); n != perNode {
		t.Fatalf("%d lines", n)
	}
}

// Whatever the record holds, the memory opens, stays bounded and works.
func FuzzOpen(f *testing.F) {
	good, _ := json.Marshal([]node{{Device: make([]byte, 32), Role: RoleEntry, Lines: []string{"x"}, LastOK: start.Unix()}})
	f.Add(good)
	f.Add(good[:len(good)/2])
	f.Add([]byte(`[null,{},{"d":null,"ok":9223372036854775807,"f":-9223372036854775808}]`))
	f.Add([]byte(`{"d":1}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		m := open(raw)
		list, lines := m.List(), m.Lines()
		if len(list) > Max || len(lines) > Max*perNode {
			t.Fatalf("%d nodes, %d lines", len(list), len(lines))
		}
		for _, r := range list {
			m.Failed(r.Device)
			m.Forget(r.Device)
		}
	})
}
