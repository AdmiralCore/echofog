package mobile

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/pkg/dto"
)

// To save a received file the host asks for where it lies; the page can neither call the command nor see the answer.
func TestTheHostIsToldWhereAReceivedFileLies(t *testing.T) {
	host, hostHex, self, dir, _ := pairForFiles(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	data := bytes.Repeat([]byte("echofog "), 10<<10)
	src := filepath.Join(t.TempDir(), "setup.apk")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := host.app.SendFile(ctx, self, src); err != nil {
		t.Fatal(err)
	}
	var offered dto.FileTransferDTO
	eventually(t, "the offer is listed", func() bool {
		l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", hostHex)
		if len(l) != 1 {
			return false
		}
		offered = l[0]
		return offered.State == "offered"
	})
	where := func(id string) (string, error) {
		raw, _ := json.Marshal(map[string]string{"id": id})
		return Call("file_path", string(raw))
	}
	// what is not here yet has no place
	if out, err := where(offered.ID); err == nil {
		t.Fatalf("an offer that was not taken: %s", out)
	}
	must[dto.FileTransferDTO](t, "AcceptFile", offered.ID)
	eventually(t, "the file is here", func() bool {
		return must[[]dto.FileTransferDTO](t, "ListFileTransfers", "")[0].State == "done"
	})
	out, err := where(offered.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Path  string `json:"path"`
		Name  string `json:"name"`
		Risky bool   `json:"risky"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(got.Path); !bytes.Equal(b, data) || filepath.Dir(got.Path) != filepath.Join(dir, "files") ||
		got.Name != "setup.apk" || !got.Risky {
		t.Fatalf("file_path = %s", out)
	}
	for _, id := range []string{"", "nothing", "../x", offered.ID + "0"} {
		if out, err := where(id); err == nil {
			t.Errorf("file_path(%q) = %s", id, out)
		}
	}
	// a file that was moved out of the app's folder is not given away; neither is a link
	moved := filepath.Join(filepath.Dir(dir), "elsewhere.bin")
	if err := os.Rename(got.Path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, got.Path); err == nil {
		if out, err := where(offered.ID); err == nil {
			t.Fatalf("a link: %s", out)
		}
	}
	if out, err := where(offered.ID); err == nil || strings.Contains(err.Error(), dir) {
		t.Fatalf("a missing file: %s %v", out, err)
	}
}

// Only a finished transfer whose file lies right in the app's folder of received files has a place the host is told.
func TestOnlyAFinishedFileInTheFilesFolderHasAPlace(t *testing.T) {
	root := t.TempDir()
	files := filepath.Join(root, "files")
	inside := filepath.Join(files, "a.bin")
	outside := filepath.Join(root, "outbox", "k1", "b.bin")
	deeper := filepath.Join(files, "sub", "c.bin")
	for _, p := range []string{inside, outside, deeper} {
		writeIn(t, p, []byte("x"))
	}
	done := func(p string) dto.FileTransferDTO {
		return dto.FileTransferDTO{ID: "i", Name: "a.bin", State: "done", Path: p}
	}
	if got, err := placeOf(files, done(inside)); err != nil || got != inside {
		t.Fatalf("a finished file of the folder: %q %v", got, err)
	}
	bad := map[string]dto.FileTransferDTO{
		"outside the folder": done(outside),
		"deeper":             done(deeper),
		"the folder itself":  done(files),
		"relative":           done("files/a.bin"),
		"no path":            done(""),
		"missing":            done(filepath.Join(files, "nothing.bin")),
		"active":             {ID: "i", State: "active", Path: inside},
		"offered":            {ID: "i", State: "offered", Path: inside},
		"failed":             {ID: "i", State: "failed", Path: inside},
		"cleared":            {ID: "i", State: "done", Path: inside, Cleared: true},
	}
	for what, tr := range bad {
		if got, err := placeOf(files, tr); err == nil {
			t.Errorf("%s: %q was given", what, got)
		} else if strings.Contains(err.Error(), root) {
			t.Errorf("%s: the refusal names a path: %v", what, err)
		}
	}
}
