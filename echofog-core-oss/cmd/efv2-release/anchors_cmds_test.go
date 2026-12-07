package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
)

func anchorText(nodes ...int) string {
	var sb strings.Builder
	sb.WriteString("# the anchors of the release\n")
	for _, n := range nodes {
		fmt.Fprintf(&sb, "anchor %064x %064x pilot 64500 noise3://192.0.2.10:4430?mask=%s\n", n, n+1000, strings.Repeat("02", 32))
	}
	return sb.String()
}

// The owner signs the anchor list of a release with a release key that is not in the repository: the
// list opens under that key, with its seq and its anchors, and under no other.
func TestAnchorsSign(t *testing.T) {
	dir := t.TempDir()
	priv, pub := keygen(t, dir, "release")
	_, other := keygen(t, dir, "other")
	text := filepath.Join(dir, "anchors.txt")
	if err := os.WriteFile(text, []byte(anchorText(1, 2)), 0o644); err != nil {
		t.Fatal(err)
	}
	notAfter := time.Now().Add(30 * 24 * time.Hour).Unix()
	signed := filepath.Join(dir, "anchors.bin")
	out := mustDo(t, "anchors", "sign", "--list", text, "--key", priv, "--seq", "7", "--not-after", itoa(notAfter), "--out", signed)
	if !strings.Contains(out, "seq 7") || !strings.Contains(out, "2 anchors") {
		t.Fatalf("sign printed %q", out)
	}
	raw, err := os.ReadFile(signed)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		key  string
		bad  bool
		edit func([]byte)
	}{
		"the release key": {key: pub},
		"another key":     {key: other, bad: true},
		"a changed byte":  {key: pub, bad: true, edit: func(b []byte) { b[bytes.Index(b, []byte("pilot"))+4] = 'u' }},
	} {
		set, err := keys.ParseText(tc.key)
		if err != nil {
			t.Fatal(err)
		}
		b := append([]byte(nil), raw...)
		if tc.edit != nil {
			tc.edit(b)
		}
		l, err := bootstrap.OpenAnchorList(b, []keys.AKey{set}, time.Now())
		if tc.bad {
			if err == nil {
				t.Errorf("%s: the list opened", name)
			}
			continue
		}
		if err != nil || l.Seq != 7 || len(l.Anchors) != 2 || l.Anchors[0].Operator != "pilot" {
			t.Errorf("%s: %+v, %v", name, l, err)
		}
	}
}

// The key comes from a file or from the environment, never from the command line; a list that is
// no list of anchors is not signed, and nothing is written for it.
func TestAnchorsSignRefusals(t *testing.T) {
	dir := t.TempDir()
	priv, _ := keygen(t, dir, "release")
	notAfter := itoa(time.Now().Add(time.Hour).Unix())
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := write("good.txt", anchorText(1))
	for name, args := range map[string][]string{
		"a bad line":         {"--list", write("bad.txt", "hello\n"), "--key", priv},
		"no anchors":         {"--list", write("empty.txt", "# none\n"), "--key", priv},
		"an anchor twice":    {"--list", write("twice.txt", anchorText(1, 1)), "--key", priv},
		"no key at all":      {"--list", good},
		"a missing key file": {"--list", good, "--key", filepath.Join(dir, "no.key")},
		"a seq of zero":      {"--list", good, "--key", priv, "--seq", "0"},
	} {
		out := filepath.Join(dir, "x.bin")
		a := append([]string{"anchors", "sign", "--not-after", notAfter, "--seq", "1", "--out", out}, args...)
		if _, err := do(t, a...); err == nil {
			t.Errorf("%s: signed", name)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: wrote a file", name)
			_ = os.Remove(out)
		}
	}
	// a term that is already past, or in milliseconds, or years away is a slip
	for name, term := range map[string]int64{
		"a term in the past":     time.Now().Add(-time.Hour).Unix(),
		"a term in milliseconds": time.Now().Add(time.Hour).UnixMilli(),
		"a term of ten years":    time.Now().AddDate(10, 0, 0).Unix(),
	} {
		out := filepath.Join(dir, "term.bin")
		if _, err := do(t, "anchors", "sign", "--list", good, "--key", priv, "--seq", "1", "--not-after", itoa(term), "--out", out); err == nil {
			t.Errorf("%s: signed", name)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: wrote a file", name)
			_ = os.Remove(out)
		}
	}
	// the environment variable stands in for the key file
	seed, err := os.ReadFile(priv)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EFV2_RELEASE_KEY", strings.TrimSpace(string(seed)))
	out := filepath.Join(dir, "env.bin")
	mustDo(t, "anchors", "sign", "--list", good, "--seq", "1", "--not-after", notAfter, "--out", out)
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		t.Fatalf("no signed list from the environment key: %v", err)
	}
	if _, err := do(t, "anchors"); err == nil {
		t.Error("anchors without a sub-command")
	}
	if _, err := do(t, "anchors", "frobnicate"); err == nil {
		t.Error("an unknown sub-command")
	}
}
