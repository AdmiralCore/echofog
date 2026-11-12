package servernode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The installer leaves the join link in a private file with the reminder to copy and delete it.
func TestWriteJoinLinkIsPrivate(t *testing.T) {
	dir := t.TempDir()
	const link = "echofog://join?v=2&card=AQIDBA"
	if err := writeJoinLink(dir, link, "ru"); err != nil {
		t.Fatalf("writeJoinLink: %v", err)
	}
	p := filepath.Join(dir, joinLinkFileName)
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("no %s: %v", joinLinkFileName, err)
	}
	if os.PathSeparator == '/' && fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("%s is open to others: %v", joinLinkFileName, fi.Mode())
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), link) {
		t.Fatalf("the file does not hold the link:\n%s", raw)
	}
	if !strings.Contains(strings.ToLower(string(raw)), "скопируйте и удалите") {
		t.Fatalf("the file has no reminder to copy and delete it:\n%s", raw)
	}
}
