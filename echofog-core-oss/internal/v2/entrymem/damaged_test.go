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

// A record above maxRecord is not read although it is good JSON; one under it is. Neither is written
// over at the start, nor is anything beside it.
func TestTheLimitOfTheRecord(t *testing.T) {
	sized := func(size int) []byte {
		one := node{Device: make([]byte, 32), LastOK: start.Unix()}
		raw, err := json.Marshal([]node{one})
		if err != nil {
			t.Fatal(err)
		}
		// the role takes what is missing: its field is written already, empty
		one.Role = strings.Repeat("r", size-len(raw))
		if raw, err = json.Marshal([]node{one}); err != nil || len(raw) != size || !json.Valid(raw) {
			t.Fatalf("%d bytes, %v", len(raw), err)
		}
		return raw
	}
	for _, c := range []struct{ size, nodes int }{{maxRecord - 1, 1}, {maxRecord + 1, 0}} {
		raw := sized(c.size)
		store := kv{string(recordKey): raw, "beside": []byte("kept")}
		m := Open(store, func() time.Time { return start })
		if n := len(m.List()); n != c.nodes {
			t.Fatalf("%d bytes: %d nodes, want %d", c.size, n, c.nodes)
		}
		if !bytes.Equal(store[string(recordKey)], raw) || string(store["beside"]) != "kept" || len(store) != 2 {
			t.Fatalf("%d bytes: the store was written", c.size)
		}
	}
}
