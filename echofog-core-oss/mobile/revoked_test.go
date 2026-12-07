package mobile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEraseDirLeavesNothingOfTheProfile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{linkedFile, "store/000.vlog", "files/photo.jpg"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := eraseDir(dir); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 0 || LinkedProfile(dir) {
		t.Fatalf("left %d entries: %v", len(left), err)
	}
}
