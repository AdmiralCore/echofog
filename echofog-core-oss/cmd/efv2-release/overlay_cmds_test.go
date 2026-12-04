package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBootstrapOverlay: the release build takes the signed list from a file outside the tree
// through a go build overlay; the source file stays empty. A file that is no signed list is refused.
func TestBootstrapOverlay(t *testing.T) {
	dir := t.TempDir()
	priv, pub := keygen(t, dir, "list")
	_, other := keygen(t, dir, "other")
	text := filepath.Join(dir, "list.txt")
	line := "noise3://192.0.2.10:4430?mask=" + strings.Repeat("02", 32) + "&device=" + strings.Repeat("01", 32)
	if err := os.WriteFile(text, []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	signed := filepath.Join(dir, "list.bin")
	mustDo(t, "bootstrap-sign", "--list", text, "--key", priv, "--seq", "1",
		"--not-after", itoa(time.Now().Add(time.Hour).Unix()), "--out", signed)

	core := filepath.Join("..", "..")
	out := filepath.Join(dir, "overlay.json")
	printed := mustDo(t, "bootstrap-overlay", "--list", signed, "--keys", pub, "--core", core, "--out", out)
	if !strings.Contains(printed, "bootstrap.listKeysSpec="+pub) {
		t.Fatalf("overlay printed %q", printed)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Replace map[string]string }
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.Abs(filepath.Join(core, "internal", "v2", "bootstrap", "release", "list.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Replace) != 1 || doc.Replace[want] != signed {
		t.Fatalf("overlay %s", raw)
	}
	if st, err := os.Stat(want); err != nil || st.Size() != 0 {
		t.Fatalf("the source list changed: %v", err)
	}
	for name, args := range map[string][]string{
		"a text list":   {"--list", text, "--keys", pub, "--core", core},
		"a missing one": {"--list", filepath.Join(dir, "no"), "--keys", pub, "--core", core},
		"another key":   {"--list", signed, "--keys", other, "--core", core},
		"another tree":  {"--list", signed, "--keys", pub, "--core", dir},
	} {
		bad := filepath.Join(dir, "bad.json")
		if _, err := do(t, append([]string{"bootstrap-overlay", "--out", bad}, args...)...); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(bad); err == nil {
			t.Errorf("%s: wrote an overlay", name)
		}
	}
}
