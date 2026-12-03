package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// pngBytes is a picture by its signature: eight bytes of the header and some more.
func pngBytes(n int) []byte {
	b := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, n)...)
	_, _ = rand.Read(b[8:])
	return b
}

// mp4Bytes is a video by its signature: a box of the type ftyp.
func mp4Bytes(n int) []byte {
	b := append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 2, 0, 'i', 's', 'o', 'm', 'm', 'p', '4', '1'}, make([]byte, n)...)
	_, _ = rand.Read(b[24:])
	return b
}

// settle ends every transfer of the nodes when the test is over and waits until none is running: a file that is
// still open (served or being fetched) keeps Windows from removing the temporary directory.
func settle(t *testing.T, ns []*gNode) {
	t.Helper()
	t.Cleanup(func() {
		for _, n := range ns {
			l, _ := n.app.ListFileTransfers("")
			for _, x := range l {
				_ = n.app.CancelFile(x.ID)
			}
		}
		for i := 0; i < 60; i++ {
			busy := false
			for _, n := range ns {
				l, _ := n.app.ListFileTransfers("")
				for _, x := range l {
					busy = busy || x.State == app.FileActive
				}
			}
			if !busy {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
}

// lookWithFile: the owner puts the media in the files of the group and publishes a look that names it.
func lookWithFile(t *testing.T, w *gWorld, owner *gNode, id string, data []byte) string {
	t.Helper()
	ctx := context.Background()
	fid, err := owner.app.PutGroupLookFile(ctx, id, "фон.png", data)
	if err != nil {
		t.Fatalf("the owner puts the file: %v", err)
	}
	if err := owner.app.SetGroupLook(ctx, id, lookJSON, fid); err != nil {
		t.Fatalf("the owner publishes the look: %v", err)
	}
	w.drain()
	return fid
}

func TestLookFileKindBySignature(t *testing.T) {
	cases := []struct {
		name string
		b    []byte
		want string
	}{
		{"png", pngBytes(10), "image"},
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4, 5, 6, 7, 8}, "image"},
		{"gif", []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"), "image"},
		{"webp", []byte("RIFF\x10\x00\x00\x00WEBPVP8 abcd"), "image"},
		{"mp4", mp4Bytes(10), "video"},
		{"webm", []byte{0x1a, 0x45, 0xdf, 0xa3, 0x9f, 0x42, 0x86, 0x81, 1, 2, 3, 4}, "video"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>x</script></svg>`), ""},
		{"html", []byte("<html><body>x</body></html>"), ""},
		{"exe", []byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00"), ""},
		{"text", []byte("просто текст, не картинка"), ""},
		{"empty", nil, ""},
		{"short png", []byte{0x89, 'P', 'N'}, ""},
		{"riff without webp", []byte("RIFF\x10\x00\x00\x00WAVEfmt abcd"), ""},
	}
	for _, c := range cases {
		if got := app.LookFileKind(c.b); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGroupLookFileReachesAMemberThroughTheFilesOfTheGroup(t *testing.T) {
	w, ns, id := team(t, 3)
	data := pngBytes(40000)
	settle(t, ns)
	fid := lookWithFile(t, w, ns[0], id, data)
	ctx := context.Background()

	if got, err := ns[0].app.GetGroupLookFile(ctx, id, fid); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("the owner reads its own file: %d bytes, %v", len(got), err)
	}
	// a member has not got the file yet: the first call asks for it and says "not yet", no error
	got, err := ns[1].app.GetGroupLookFile(ctx, id, fid)
	if err != nil || got != nil {
		t.Fatalf("the first call of a member: %d bytes, %v; want nil, nil", len(got), err)
	}
	until(t, "the file to arrive", func() bool {
		b, err := ns[1].app.GetGroupLookFile(ctx, id, fid)
		return err == nil && bytes.Equal(b, data)
	})
}

func TestGroupLookFileNeedsTheRightToPublish(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	if err := ns[0].app.GroupSetRole(ctx, id, ns[1].nodeHex(), "admin"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for i, n := range ns[1:] {
		if _, err := n.app.PutGroupLookFile(ctx, id, "фон.png", pngBytes(100)); !errors.Is(err, app.ErrNoRight) {
			t.Errorf("member %d without the right: %v, want ErrNoRight", i+1, err)
		}
	}
	w.drain()
	for i, n := range ns {
		if len(incoming(n)) != 0 {
			t.Errorf("node %d has a file the refused attempts must not have made", i)
		}
	}
}

func TestGroupLookFileLimits(t *testing.T) {
	_, ns, id := team(t, 2)
	ctx := context.Background()
	if _, err := ns[0].app.PutGroupLookFile(ctx, id, "огромный.png", pngBytes(app.MaxLookFile)); !errors.Is(err, app.ErrFileTooLarge) {
		t.Errorf("a file over the limit: %v, want ErrFileTooLarge", err)
	}
	bad := map[string][]byte{
		"text":  []byte("текст"),
		"svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`),
		"empty": nil,
	}
	for name, b := range bad {
		if _, err := ns[0].app.PutGroupLookFile(ctx, id, "x", b); !errors.Is(err, app.ErrBadFile) {
			t.Errorf("%s: %v, want ErrBadFile", name, err)
		}
	}
	if _, err := ns[0].app.PutGroupLookFile(ctx, strings.Repeat("0", 32), "x.png", pngBytes(10)); !errors.Is(err, app.ErrNoGroup) {
		t.Errorf("a group this node is not in: %v, want ErrNoGroup", err)
	}
	settle(t, ns)
	fid, err := ns[0].app.PutGroupLookFile(ctx, id, "ok.mp4", mp4Bytes(2000))
	if err != nil || len(fid) != 32 {
		t.Errorf("a video at the limits: %q %v", fid, err)
	}
}

// Only the file the current look names is given, and only in the group it belongs to.
func TestGroupLookFileOnlyTheCurrentOneOfThisGroup(t *testing.T) {
	w, ns, a := team(t, 2)
	ctx := context.Background()
	g2, err := ns[0].app.CreateGroup(ctx, "Другая", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ns[0].app.GroupInviteCreate(ctx, g2.ID, app.InviteSpec{TTL: time.Hour})
	if _, err := ns[1].app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	old := lookWithFile(t, w, ns[0], a, pngBytes(1000))
	other := lookWithFile(t, w, ns[0], g2.ID, pngBytes(1000))
	cur := lookWithFile(t, w, ns[0], a, pngBytes(2000)) // replaces the look of a: old is no longer the file of it
	settle(t, ns)
	for _, n := range ns {
		if _, err := n.app.GetGroupLookFile(ctx, a, cur); err != nil {
			t.Errorf("the current file: %v", err)
		}
		if _, err := n.app.GetGroupLookFile(ctx, a, old); !errors.Is(err, app.ErrLookFile) {
			t.Errorf("an old file: %v, want ErrLookFile", err)
		}
		if _, err := n.app.GetGroupLookFile(ctx, a, other); !errors.Is(err, app.ErrLookFile) {
			t.Errorf("a file of another group: %v, want ErrLookFile", err)
		}
		if _, err := n.app.GetGroupLookFile(ctx, a, strings.Repeat("ab", 16)); !errors.Is(err, app.ErrLookFile) {
			t.Errorf("a file id nobody has: %v, want ErrLookFile", err)
		}
		if _, err := n.app.GetGroupLookFile(ctx, a, "не hex"); !errors.Is(err, app.ErrLookFile) {
			t.Errorf("a file id that is not an id: %v, want ErrLookFile", err)
		}
		if _, err := n.app.GetGroupLookFile(ctx, strings.Repeat("0", 32), cur); err == nil {
			t.Error("a group this node is not in gave a file")
		}
	}
	// the file of another group is not given even when this group's look names its id
	if err := ns[0].app.SetGroupLook(ctx, a, lookJSON, other); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := ns[1].app.GetGroupLookFile(ctx, a, other); !errors.Is(err, app.ErrLookFile) {
		t.Errorf("a look that names a file of another group: %v, want ErrLookFile", err)
	}
}

// A look can name any file of the group; what is not a picture or a video is never given to the screen.
func TestGroupLookFileOfAWrongKindIsNotGiven(t *testing.T) {
	w, ns, id := team(t, 2)
	ctx := context.Background()
	path, _ := writeTemp(t, 3000)
	settle(t, ns)
	tr, err := ns[0].app.SendGroupFile(ctx, id, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := ns[0].app.SetGroupLook(ctx, id, lookJSON, tr.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if b, err := ns[0].app.GetGroupLookFile(ctx, id, tr.ID); !errors.Is(err, app.ErrLookFile) || b != nil {
		t.Errorf("the owner: %d bytes, %v", len(b), err)
	}
	// an ordinary file is not asked for by the look (it is not the service message of the look): the member takes it
	until(t, "the offer", func() bool { _, err := ns[1].app.AcceptFile(tr.ID); return err == nil })
	until(t, "the file to arrive", func() bool {
		x, _ := ns[1].app.GetFileTransfer(tr.ID)
		return x.State == app.FileDone
	})
	if b, err := ns[1].app.GetGroupLookFile(ctx, id, tr.ID); !errors.Is(err, app.ErrLookFile) || b != nil {
		t.Errorf("a member: %d bytes, %v", len(b), err)
	}
}
