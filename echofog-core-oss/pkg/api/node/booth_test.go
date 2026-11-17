package node

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// The node's side of the photo booth (MSG-BOOTH-1): the room's switch is read in the core, a picture is
// saved only after the room was told, and only a PNG of sane size reaches the disk.

type fakeRooms struct {
	allowed bool
	notes   []int
	err     error
}

func (f *fakeRooms) RoomSnapsAllowed(string, string) bool { return f.allowed }
func (f *fakeRooms) SendRoomSnapNote(_ context.Context, _, _, _ string, tiles int) error {
	if f.err != nil {
		return f.err
	}
	f.notes = append(f.notes, tiles)
	return nil
}

func pngB64(w, h uint32, size int) string {
	b := make([]byte, size)
	copy(b, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	binary.BigEndian.PutUint32(b[8:], 13)
	copy(b[12:], "IHDR")
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	return base64.StdEncoding.EncodeToString(b)
}

type fixedClock struct{ t time.Time }

func (c *fixedClock) now() time.Time { return c.t }

func newTestBooth(t *testing.T) (*booth, *fixedClock) {
	t.Helper()
	c := &fixedClock{t: time.Unix(1_700_000_000, 0)}
	return newBooth(t.TempDir(), c.now), c
}

func TestABoothRequestWithTheSwitchOffIsRefusedInTheCoreAndNoPictureIsSaved(t *testing.T) {
	b, _ := newTestBooth(t)
	rc := &fakeRooms{allowed: false}
	if err := b.snap(context.Background(), rc, "g", "room", "c", 4); !errors.Is(err, app.ErrSnapsOff) {
		t.Fatalf("a room with the booth off must refuse with its reason: %v", err)
	}
	if len(rc.notes) != 0 {
		t.Fatal("no note leaves when the booth is off")
	}
	if _, err := b.save(pngB64(640, 360, 400)); err == nil {
		t.Fatal("without a grant no picture is saved")
	}
}

func TestAGrantedRequestTellsTheRoomAndLetsOnePictureBeSaved(t *testing.T) {
	b, _ := newTestBooth(t)
	rc := &fakeRooms{allowed: true}
	if err := b.snap(context.Background(), rc, "g", "room", "c", 4); err != nil {
		t.Fatal(err)
	}
	if len(rc.notes) != 1 || rc.notes[0] != 4 {
		t.Fatalf("the room is told once, with the tile count: %v", rc.notes)
	}
	path, err := b.save(pngB64(640, 360, 400))
	if err != nil {
		t.Fatal(err)
	}
	if abs, err := b.pathIn(path); err != nil || filepath.Dir(abs) != filepath.Clean(b.dir) {
		t.Fatalf("the picture is in the booth folder: %q %v", abs, err)
	}
	if _, err := b.save(pngB64(640, 360, 400)); err == nil {
		t.Fatal("a grant is for one picture")
	}
}

func TestAGrantExpiresAfterSixtySeconds(t *testing.T) {
	b, c := newTestBooth(t)
	if err := b.snap(context.Background(), &fakeRooms{allowed: true}, "g", "room", "c", 2); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(61 * time.Second)
	if _, err := b.save(pngB64(640, 360, 400)); err == nil {
		t.Fatal("an old grant must not save a picture")
	}
}

func TestARefusedNoteGivesNoGrant(t *testing.T) { // too fast, or any refusal of the call layer
	b, _ := newTestBooth(t)
	rc := &fakeRooms{allowed: true, err: app.ErrEventTooFast}
	if err := b.snap(context.Background(), rc, "g", "room", "c", 3); err == nil {
		t.Fatal("the refusal reaches the caller")
	}
	if _, err := b.save(pngB64(640, 360, 400)); err == nil {
		t.Fatal("a refused request has no picture to save")
	}
}

func TestOnlyASanePNGIsWritten(t *testing.T) {
	for name, data := range map[string]string{
		"not base64": "%%%",
		"not a PNG":  base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 100))),
		"too wide":   pngB64(9000, 360, 400),
		"too tall":   pngB64(640, 9000, 400),
		"zero sized": pngB64(0, 0, 400),
		"over 8 MiB": pngB64(640, 360, 8<<20+1),
		"truncated":  base64.StdEncoding.EncodeToString([]byte{0x89, 'P', 'N', 'G'}),
	} {
		b, _ := newTestBooth(t)
		if err := b.snap(context.Background(), &fakeRooms{allowed: true}, "g", "room", "c", 2); err != nil {
			t.Fatal(err)
		}
		if _, err := b.save(data); err == nil {
			t.Errorf("%s was written", name)
		}
		if ents, _ := os.ReadDir(b.dir); len(ents) != 0 {
			t.Errorf("%s left a file", name)
		}
	}
}

func TestOnlyAFileOfTheBoothFolderCanBeSentOrDiscarded(t *testing.T) {
	b, _ := newTestBooth(t)
	for _, p := range []string{"", "/etc/passwd", filepath.Join(b.dir, "..", "x.png"), filepath.Join(b.dir, "sub", "x.png"), b.dir} {
		if _, err := b.pathIn(p); err == nil {
			t.Errorf("%q was accepted", p)
		}
	}
}

func TestTilesOutOfRangeAreRefused(t *testing.T) {
	b, _ := newTestBooth(t)
	for _, n := range []int{0, -1, 37} {
		if err := b.snap(context.Background(), &fakeRooms{allowed: true}, "g", "room", "c", n); err == nil {
			t.Errorf("%d tiles were accepted", n)
		}
	}
	if err := b.snap(context.Background(), &fakeRooms{allowed: true}, "", "", "c", 2); err == nil {
		t.Error("a call that is no group's has nobody to tell: the booth is refused")
	}
}

func TestOnlyABoothNamedRegularFileCountsAndANewFileIsNeverOverwritten(t *testing.T) {
	b, _ := newTestBooth(t)
	if err := b.ensureDir(); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(b.dir, "notes.txt")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pathIn(other); err == nil {
		t.Fatal("a file that is not named like a picture of the booth was accepted")
	}
	old := filepath.Join(b.dir, "booth-1.png")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(old, []byte("new")); err == nil {
		t.Fatal("an existing file was overwritten")
	}
	if got, _ := os.ReadFile(old); string(got) != "old" {
		t.Fatal("the existing file changed")
	}
	if err := os.Symlink(other, filepath.Join(b.dir, "booth-2.png")); err == nil {
		if _, err := b.pathIn(filepath.Join(b.dir, "booth-2.png")); err == nil {
			t.Fatal("a link was accepted as a picture")
		}
	}
}
