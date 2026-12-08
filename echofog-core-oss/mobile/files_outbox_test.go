package mobile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/pkg/dto"
)

func writeIn(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Only a plain file of the outbox, one folder down, is taken.
func TestOnlyAPlainFileOfTheOutboxIsSent(t *testing.T) {
	data := t.TempDir()
	i := &instance{outbox: filepath.Join(data, "outbox")}
	secret := filepath.Join(data, "files", "secret.txt")
	writeIn(t, secret, []byte("secret"))
	writeIn(t, filepath.Join(i.outbox, "a1", "plans.bin"), []byte("plans"))
	writeIn(t, filepath.Join(i.outbox, "a1", "deeper", "x.bin"), []byte("x"))
	writeIn(t, filepath.Join(i.outbox, "loose.bin"), []byte("x"))
	writeIn(t, filepath.Join(data, "key.txt"), []byte("key"))

	got, err := i.outboxFile("a1/plans.bin")
	if err != nil || got != filepath.Join(i.outbox, "a1", "plans.bin") {
		t.Fatalf("a copy in the outbox: %q %v", got, err)
	}
	bad := []string{"", "a1", "a1/", "/plans.bin", "loose.bin", "../files/secret.txt", "a1/../../files/secret.txt",
		"a1/deeper/x.bin", "a1/deeper", "a1/..", "a1/.", "./plans.bin", "../outbox", `a1\plans.bin`, `a1/..\..\files\secret.txt`,
		secret, got, "a1/nothing.bin", "../key.txt", "./loose.bin", "a 1/plans.bin", "a1/plans.bin\x00"}
	if err := os.Symlink(secret, filepath.Join(i.outbox, "a1", "link.txt")); err == nil {
		if err := os.Symlink(filepath.Dir(secret), filepath.Join(i.outbox, "b2")); err != nil {
			t.Fatal(err)
		}
		bad = append(bad, "a1/link.txt", "b2/secret.txt")
	} else {
		t.Logf("no symlinks here: %v", err)
	}
	for _, rel := range bad {
		if p, err := i.outboxFile(rel); err == nil {
			t.Errorf("outboxFile(%q) = %q, want a refusal", rel, p)
		} else if strings.Contains(err.Error(), data) {
			t.Errorf("outboxFile(%q): the refusal names a path: %v", rel, err)
		}
	}
	// an outbox that is a link to somewhere else is not the outbox
	elsewhere := &instance{outbox: filepath.Join(data, "outbox2")}
	if err := os.Symlink(i.outbox, elsewhere.outbox); err == nil {
		if p, err := elsewhere.outboxFile("a1/plans.bin"); err == nil {
			t.Errorf("through a linked outbox: %q", p)
		}
	}
}

func TestACopyInTheOutboxGetsACleanName(t *testing.T) {
	i := &instance{outbox: filepath.Join(t.TempDir(), "outbox")}
	writeIn(t, filepath.Join(i.outbox, "a", "photo.jpg.apk"), []byte("one"))
	got, err := i.outboxFile("a/photo.jpg.apk")
	if err != nil || got != filepath.Join(i.outbox, "a", "photo_jpg.apk") {
		t.Fatalf("outboxFile = %q %v", got, err)
	}
	if b, err := os.ReadFile(got); err != nil || string(b) != "one" {
		t.Fatalf("the renamed copy: %q %v", b, err)
	}
	// the clean name is taken: nothing is written over
	writeIn(t, filepath.Join(i.outbox, "a", "photo.jpg.apk"), []byte("two"))
	if p, err := i.outboxFile("a/photo.jpg.apk"); err == nil {
		t.Fatalf("over an existing copy: %q", p)
	}
	if b, _ := os.ReadFile(got); string(b) != "one" {
		t.Fatalf("the first copy is now %q", b)
	}
}

// The host's command offers a copy to a contact under the clean name; the answer names no path, and the copy
// goes once the contact has the file.
func TestTheHostSendsACopyFromTheOutbox(t *testing.T) {
	host, hostHex, _, dir, _ := pairForFiles(t)
	data := bytes.Repeat([]byte("echofog "), 30<<10)
	writeIn(t, filepath.Join(dir, "outbox", "k1", "pla‮ns.bin"), data)
	writeIn(t, filepath.Join(dir, "files", "theirs.bin"), data)
	send := func(args map[string]string) (string, error) {
		raw, _ := json.Marshal(args)
		return Call("file_send", string(raw))
	}
	for _, args := range []map[string]string{
		{"contact": hostHex, "file": "../files/theirs.bin"},
		{"contact": hostHex, "file": filepath.Join(dir, "files", "theirs.bin")},
		{"file": "k1/pla‮ns.bin"},
		{"contact": hostHex, "group": "00", "file": "k1/pla‮ns.bin"},
	} {
		if out, err := send(args); err == nil {
			t.Fatalf("file_send %v = %s", args, out)
		}
	}
	if l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", ""); len(l) != 0 {
		t.Fatalf("a refused send left %+v", l)
	}
	out, err := send(map[string]string{"contact": hostHex, "file": "k1/pla‮ns.bin"})
	if err != nil {
		t.Fatal(err)
	}
	var sent dto.FileTransferDTO
	if err := json.Unmarshal([]byte(out), &sent); err != nil || sent.Name != "plans.bin" || sent.Path != "" || sent.Dir != "out" || strings.Contains(out, "outbox") {
		t.Fatalf("file_send = %s (%v)", out, err)
	}
	eventually(t, "the host hears of the offer", func() bool {
		_, err := host.app.GetFileTransfer(sent.ID)
		return err == nil
	})
	if _, err := host.app.AcceptFile(sent.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the file arrives", func() bool {
		tr, err := host.app.GetFileTransfer(sent.ID)
		if err != nil || tr.State != "done" || tr.Name != "plans.bin" {
			return false
		}
		got, _ := os.ReadFile(tr.Path)
		return bytes.Equal(got, data)
	})
	eventually(t, "the copy goes once the contact has the file", func() bool {
		_, err := os.Stat(filepath.Join(dir, "outbox", "k1"))
		l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", "")
		return os.IsNotExist(err) && len(l) == 1 && l[0].State == "done" && l[0].Cleared && l[0].Path == ""
	})
}

// The host's command sends copies of the outbox as one album; what is not a plain copy, or is too many or too few,
// is refused before anything is offered.
func TestTheHostSendsAnAlbumFromTheOutbox(t *testing.T) {
	_, hostHex, _, dir, _ := pairForFiles(t)
	// Windows cannot delete a file that is open: the album's sources are given back before the folder is removed
	t.Cleanup(func() {
		ts, _ := page[[]dto.FileTransferDTO](t, "ListFileTransfers", "")
		for _, tr := range ts {
			_, _ = page[struct{}](t, "CancelFile", tr.ID)
		}
		_ = Stop()
	})
	pic := bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0}, 2048)
	var rels []string
	for _, n := range []string{"a1", "a2", "a3"} {
		writeIn(t, filepath.Join(dir, "outbox", n, "p.jpg"), pic)
		rels = append(rels, n+"/p.jpg")
	}
	writeIn(t, filepath.Join(dir, "files", "theirs.jpg"), pic)
	send := func(args map[string]any) (string, error) {
		raw, _ := json.Marshal(args)
		return Call("album_send", string(raw))
	}
	many := make([]string, 11)
	for n := range many {
		many[n] = rels[0]
	}
	for _, args := range []map[string]any{
		{"contact": hostHex, "files": []string{rels[0], "../files/theirs.jpg"}},
		{"contact": hostHex, "files": []string{rels[0], filepath.Join(dir, "files", "theirs.jpg")}},
		{"contact": hostHex, "files": []string{rels[0]}},
		{"contact": hostHex, "files": []string{}},
		{"contact": hostHex, "files": many},
		{"files": rels},
		{"contact": hostHex, "group": "00", "files": rels},
	} {
		if out, err := send(args); err == nil {
			t.Fatalf("album_send %v = %s", args, out)
		}
	}
	if l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", ""); len(l) != 0 {
		t.Fatalf("a refused album left %+v", l)
	}
	if out, err := send(map[string]any{"contact": hostHex, "files": rels, "caption": "три"}); err != nil || strings.Contains(out, "outbox") {
		t.Fatalf("album_send = %q %v", out, err)
	}
	if l := must[[]dto.FileTransferDTO](t, "ListFileTransfers", ""); len(l) != 3 {
		t.Fatalf("the album is %d transfers, want 3", len(l))
	}
}
