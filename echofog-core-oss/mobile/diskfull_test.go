package mobile

import (
	"encoding/json"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The phone starts on a full disk, and its window hears of the disk under the name it listens to.
func TestDiskFullOnThePhone(t *testing.T) {
	was := freeSpace
	t.Cleanup(func() { freeSpace = was })
	freeSpace = func(string) (uint64, error) { return 0, nil }
	cfg, _ := json.Marshal(config{DataDir: t.TempDir(), Ephemeral: true})
	if err := Start(string(cfg), &fakeCallbacks{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []app.NoticeKind{app.NoticeDiskLow, app.NoticeDiskFull, app.NoticeDiskOK} {
		var ev struct {
			Event string
			Data  struct{ Kind, Text string }
		}
		if err := json.Unmarshal([]byte(noticeEvent(app.Notice{Kind: kind, Text: "x"})), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Event != "app:notice" || ev.Data.Kind != string(kind) || ev.Data.Text != "x" {
			t.Fatalf("%s: %+v", kind, ev)
		}
	}
}
