package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// openOf counts the descriptors of this process that lie in dir (Linux: /proc/self/fd).
func openOf(t *testing.T, dir string) int {
	t.Helper()
	ents, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skip("no /proc: the open sources cannot be counted here")
	}
	n := 0
	for _, e := range ents {
		if to, err := os.Readlink(filepath.Join("/proc/self/fd", e.Name())); err == nil && strings.HasPrefix(to, dir+string(filepath.Separator)) {
			n++
		}
	}
	return n
}

// POLISH-2: the sources of an album (one open file per picture) are held while its offers wait, and closed when the
// offers run out because nobody took them in time. (The sender is not told when the receiver declines: DeclineFile
// tells nobody, so a refusal frees nothing until the offer expires; that is how it was designed, see the report.)
func TestTheSourcesOfAnAlbumAreClosedWhenItsOffersExpire(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("counts descriptors by /proc")
	}
	groupWorldConfig = func(c *app.Config) { c.FileLimits.OfferTTL, c.FileLimits.GroupOfferTTL = time.Hour, 3*time.Hour }
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, g := team(t, 2)
	alice := ns[0]
	paths := pictures(t, 3)
	dir := filepath.Dir(paths[0])
	sent, err := alice.app.SendGroupAlbum(context.Background(), g, "", "", paths, "три")
	if err != nil || len(sent) != 3 {
		t.Fatalf("SendGroupAlbum: %d %v", len(sent), err)
	}
	t.Cleanup(func() {
		for _, tr := range sent {
			_ = alice.app.CancelFile(tr.ID)
		}
	})
	if got := openOf(t, dir); got != 3 {
		t.Fatalf("%d sources open while the offers wait, want 3", got)
	}
	w.clk.off.Add(int64(4 * time.Hour))
	for _, tr := range sent {
		got, _ := alice.app.GetFileTransfer(tr.ID) // reading sweeps the offers nobody took
		if got.State != app.FileFailed || got.Error != app.FileErrExpired {
			t.Fatalf("an offer nobody took: %+v", got)
		}
	}
	if got := openOf(t, dir); got != 0 {
		t.Fatalf("%d sources still open after the offers expired", got)
	}
}
