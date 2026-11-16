package node

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
)

// The window reads and sends only the clips this node cut, and shows the real window (MSG-REWIND-1b).

func TestOnlyAFileDirectlyInTheClipFolderIsAClip(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "clip-1.mp4")
	if err := os.WriteFile(good, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := clipInFolder(dir, good); err != nil || got == "" {
		t.Fatalf("a clip in the folder: %v", err)
	}
	other := t.TempDir()
	for name, bad := range map[string]string{
		"empty":         "",
		"the folder":    dir,
		"outside":       filepath.Join(other, "clip.mp4"),
		"parent":        filepath.Join(dir, "..", "secret.txt"),
		"subfolder":     filepath.Join(dir, "sub", "clip.mp4"),
		"dots inside":   filepath.Join(dir, "sub", "..", "..", "x"),
		"relative step": "../etc/passwd",
	} {
		if _, err := clipInFolder(dir, bad); !errors.Is(err, ErrClipPath) {
			t.Errorf("%s: %q was accepted: %v", name, bad, err)
		}
	}
	if _, err := clipInFolder("", good); !errors.Is(err, ErrClipPath) {
		t.Fatal("no folder, no clip")
	}
}

func TestTheStatusTellsTheRealWindowAndTheGate(t *testing.T) {
	st := call.RewindStatus{
		Window: call.RewindWindow{Span: 46 * time.Second, Budget: 200 << 20, Bytes: 190 << 20, Groups: 23},
		Behind: 12 * time.Second, Rewound: true, Short: true, Allowed: true, Enabled: true,
	}
	d := statusDTO(st, true)
	if !d.Supported || d.WindowSeconds != 46 || d.BehindSeconds != 12 || !d.Short || !d.Rewound || !d.ClipsAllowed || d.BudgetMB != 200 {
		t.Fatalf("%+v", d)
	}
	if d := statusDTO(st, false); d.ClipsAllowed {
		t.Fatal("the room's switch off: no clips, whatever the stream says")
	}
	st.Allowed = false
	if d := statusDTO(st, true); d.ClipsAllowed {
		t.Fatal("the stream's own ban: no clips, whatever the room says")
	}
	if d := statusDTO(call.RewindStatus{}, true); d.Supported {
		t.Fatalf("nothing kept and nothing switched on is not a buffer: %+v", d)
	}
}
