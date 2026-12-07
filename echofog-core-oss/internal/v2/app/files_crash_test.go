package app_test

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// doneLost drops the write of a finished transfer while lose is set: the process was killed right after the file
// took its final name.
type doneLost struct {
	store.KV
	lose *bool
}

func (k doneLost) Put(key, v []byte) error {
	if *k.lose && bytes.Contains(v, []byte(`"s":"done"`)) {
		return errors.New("the process is gone")
	}
	return k.KV.Put(key, v)
}

func (k doneLost) PutTTL(key, v []byte, _ time.Duration) error { return k.Put(key, v) }

func onDisk(t *testing.T, dir string) (names []string) {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// A download whose file was renamed into place and whose "done" was not written is done after the restart: one file,
// no "name (1)", nothing fetched again.
func TestKilledBetweenTheRenameAndDone(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	lose := true
	b.appKV = doneLost{b.rig.kv, &lose}
	b.reboot(nil)
	id := offered(t, a, b, "report.bin")
	if _, err := b.app.AcceptFile(id); err != nil {
		t.Fatal(err)
	}
	b.waitState(id, app.FileDone) // in memory only
	if got := onDisk(t, b.dir); len(got) != 1 || got[0] != "report.bin" {
		t.Fatalf("after the download: %v", got)
	}
	calls, _, _ := b.net.stats()
	lose = false
	b.reboot(nil)
	b.waitState(id, app.FileDone)
	got := onDisk(t, b.dir)
	if len(got) != 1 || strings.Contains(got[0], "(1)") {
		t.Fatalf("after the restart: %v", got)
	}
	if after, _, _ := b.net.stats(); after != calls {
		t.Fatalf("fetched again: %d calls, had %d", after, calls)
	}
	if tr := b.state(id); tr.Path == "" {
		t.Fatalf("no path: %+v", tr)
	}
}

// A file of the same name whose bytes are not the offered ones is not taken for the download.
func TestAnotherFileOfTheSameNameIsNotTheDownload(t *testing.T) {
	a, b, ids := receiving(t, app.FileLimits{}, 1)
	_ = a
	calls, _, _ := b.net.stats()
	b.reboot(func() {
		for _, name := range onDisk(t, b.dir) {
			if strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".leaves") || strings.HasSuffix(name, ".bits") {
				_ = os.Remove(b.dir + string(os.PathSeparator) + name)
			}
		}
		if err := os.WriteFile(b.dir+string(os.PathSeparator)+"0.bin", make([]byte, 2*chunk), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	until(t, "the fetch to start again", func() bool { n, _, _ := b.net.stats(); return n > calls })
	close(b.net.block)
	b.waitState(ids[0], app.FileDone)
	if got := onDisk(t, b.dir); len(got) != 2 {
		t.Fatalf("want the other file and the download: %v", got)
	}
}
