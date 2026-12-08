package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A line with a term makes the whole list unusable on the day it passes, so none is signed. Every
// card link has a term.
func TestBootstrapSignRefusesALineThatExpires(t *testing.T) {
	dir := t.TempDir()
	priv, _ := keygen(t, dir, "release")
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "protocol", "v2", "vectors", "link.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Contact struct {
			Link string `json:"link"`
		} `json:"contact"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil || !strings.HasPrefix(vectors.Contact.Link, "echofog:") {
		t.Fatalf("no contact link in the vectors: %v", err)
	}
	list := filepath.Join(dir, "list.txt")
	text := "# entry nodes\r\n" + addressLine + "\r\n  " + vectors.Contact.Link + "\r\n"
	if err := os.WriteFile(list, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "list.bin")
	_, err = do(t, "bootstrap-sign", "--list", list, "--key", priv, "--seq", "2",
		"--not-after", itoa(time.Now().Add(30*24*time.Hour).Unix()), "--out", out)
	if err == nil {
		t.Fatal("a list with a card was signed")
	}
	if msg := err.Error(); !strings.Contains(msg, "line 3:") || !strings.Contains(msg, "строка со сроком истечёт") {
		t.Fatalf("refused with %q", msg)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("a file was written")
	}
}

var addressLine = "noise3://192.0.2.10:4430?mask=" + strings.Repeat("02", 32) + "&device=" + strings.Repeat("01", 32)

// The shape of the official lists: address lines of two suites, and from seq 2 the name server.
func TestBootstrapSignTakesTheOfficialShape(t *testing.T) {
	dir := t.TempDir()
	priv, pub := keygen(t, dir, "release")
	first := "# entry nodes\n" + addressLine + "\n" +
		"reality2-quic://192.0.2.11:443?mask=" + strings.Repeat("03", 32) + "&sni=example.org&device=" + strings.Repeat("04", 32) + "\n"
	second := first + "# name server\n#names v=1 key=AA device=AA node=AA role=primary\n"
	for seq, text := range map[string]string{"1": first, "2": second} {
		list := filepath.Join(dir, "list"+seq+".txt")
		if err := os.WriteFile(list, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		signed := filepath.Join(dir, "list"+seq+".bin")
		mustDo(t, "bootstrap-sign", "--list", list, "--key", priv, "--seq", seq,
			"--not-after", itoa(time.Now().Add(30*24*time.Hour).Unix()), "--out", signed)
		if out := mustDo(t, "bootstrap-verify", "--keys", pub, signed); !strings.Contains(out, "2 entries") {
			t.Fatalf("seq %s: verify printed %q", seq, out)
		}
	}
}
