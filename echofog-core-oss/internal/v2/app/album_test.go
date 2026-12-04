package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/files"
)

// ---- E29-ALBUM-1: several pictures as one album (docs/protocol/v2/album.md) -----------------------------------------

type albumMeta struct {
	Album *struct {
		ID    string   `json:"id"`
		I     int      `json:"i"`
		N     int      `json:"n"`
		Fids  []string `json:"fids"`
		NoCap bool     `json:"nocap"`
	} `json:"album"`
}

func albumTag(t *testing.T, metadata string) albumMeta {
	t.Helper()
	var m albumMeta
	if err := json.Unmarshal([]byte(metadata), &m); err != nil || m.Album == nil {
		t.Fatalf("metadata %q: %v", metadata, err)
	}
	return m
}

func pictures(t *testing.T, n int) []string {
	t.Helper()
	dir := t.TempDir()
	out := make([]string, n)
	for i := range out {
		out[i] = filepath.Join(dir, fmt.Sprintf("фото-%d.jpg", i))
		if err := os.WriteFile(out[i], []byte(fmt.Sprintf("picture %d of %s", i, dir)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// a file still offered is held open: Windows would not remove the test's directory
func cancelAll(t *testing.T, n *gNode) {
	t.Cleanup(func() {
		for _, tr := range notesOf(n) {
			_ = n.app.CancelFile(tr.ID)
		}
	})
}

func notesOf(n *gNode) []app.Transfer {
	l, _ := n.app.ListFileTransfers("")
	return l
}

func filesIn(t *testing.T, n *gNode, ref app.ChatRef) (out []convlog.Message) {
	t.Helper()
	page, err := n.app.ChatHistory(context.Background(), ref, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range slices.Backward(page.Messages) { // the page is newest first
		if m.File != nil {
			out = append(out, m)
		}
	}
	return out
}

func slowTeam(t *testing.T) (*gWorld, []*gNode, string, string) {
	t.Helper()
	w, ns, id := team(t, 2)
	ch, err := ns[0].app.GroupChannelSave(context.Background(), id, convlog.ChannelSpec{Name: "альбомы", SlowSecs: 60})
	if err != nil {
		t.Fatalf("a slow channel: %v", err)
	}
	w.drain()
	cancelAll(t, ns[0])
	cancelAll(t, ns[1])
	return w, ns, id, ch.ID
}

func TestAnAlbumOfThreeIsThreeMessagesAndOneStepOfSlowMode(t *testing.T) {
	w, ns, id, ch := slowTeam(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	paths := pictures(t, 3)
	sent, err := bob.app.SendGroupAlbum(ctx, id, ch, "", paths, "с прогулки")
	if err != nil || len(sent) != 3 {
		t.Fatalf("SendGroupAlbum: %d %v", len(sent), err)
	}
	w.drain()
	got := filesIn(t, alice, gref(id, ch))
	if len(got) != 3 {
		t.Fatalf("the other member sees %d file messages", len(got))
	}
	albumID := albumTag(t, got[0].Metadata).Album.ID
	if len(albumID) != 32 {
		t.Fatalf("the album id %q", albumID)
	}
	for i, m := range got {
		tag := albumTag(t, m.Metadata).Album
		if tag.ID != albumID || tag.I != i || tag.N != 3 || m.File.Name != filepath.Base(paths[i]) || m.File.ID != sent[i].ID {
			t.Fatalf("item %d: %+v %+v", i, tag, m.File)
		}
		want := m.File.Name // only the first carries the caption
		if i == 0 {
			want = "с прогулки"
		}
		if m.Text != want {
			t.Fatalf("item %d says %q, want %q", i, m.Text, want)
		}
	}
	// the whole album was one step: the next message waits the term of one
	var se *app.SlowModeError
	if _, err := bob.app.ChatSend(ctx, gref(id, ch), app.SendReq{Text: "ещё"}); !errors.As(err, &se) {
		t.Fatalf("a message right after the album: %v, want slow mode", err)
	}
	// and an album sooner than the term is refused whole
	if more, err := bob.app.SendGroupAlbum(ctx, id, ch, "", pictures(t, 2), ""); !errors.As(err, &se) || len(more) != 0 {
		t.Fatalf("a second album sooner than 60 s: %d %v", len(more), err)
	}
	if n := len(filesIn(t, bob, gref(id, ch))); n != 3 {
		t.Fatalf("%d file messages after the refusals", n)
	}
}

func TestTheTenthFileOfAnAlbumPassesSlowModeAndTheEleventhDoesNot(t *testing.T) {
	w, ns, id, ch := slowTeam(t)
	bob := ns[1]
	ctx := context.Background()
	if sent, err := bob.app.SendGroupAlbum(ctx, id, ch, "", pictures(t, app.MaxAlbum), ""); err != nil || len(sent) != app.MaxAlbum {
		t.Fatalf("an album of ten: %d %v", len(sent), err)
	}
	w.drain()
	got := filesIn(t, bob, gref(id, ch))
	if len(got) != app.MaxAlbum {
		t.Fatalf("%d file messages", len(got))
	}
	for _, m := range got {
		if m.Text != m.File.Name {
			t.Fatalf("an album without a caption: %q", m.Text)
		}
	}
	var se *app.SlowModeError
	err := app.SendAlbumItemForTest(bob.app, ctx, id, ch, pictures(t, 1)[0], albumTag(t, got[0].Metadata).Album.ID)
	if !errors.As(err, &se) {
		t.Fatalf("an eleventh file under the same album: %v, want slow mode", err)
	}
}

func TestAnAlbumThatIsNotOneIsRefusedAndNothingIsPosted(t *testing.T) {
	_, ns, id, ch := slowTeam(t)
	bob := ns[1]
	ctx := context.Background()
	other, _ := writeTemp(t, 100)
	missing := filepath.Join(t.TempDir(), "нет.jpg")
	for name, c := range map[string]struct {
		paths []string
		want  error
	}{
		"one":           {pictures(t, 1), app.ErrAlbumSize},
		"eleven":        {pictures(t, app.MaxAlbum+1), app.ErrAlbumSize},
		"not a picture": {append(pictures(t, 1), other), app.ErrAlbumKind},
		"missing file":  {append(pictures(t, 2), missing), app.ErrBadFile},
	} {
		if sent, err := bob.app.SendGroupAlbum(ctx, id, ch, "", c.paths, "x"); !errors.Is(err, c.want) || len(sent) != 0 {
			t.Fatalf("%s: %d %v, want %v", name, len(sent), err, c.want)
		}
	}
	if n, m := len(filesIn(t, bob, gref(id, ch))), len(notesOf(bob)); n != 0 || m != 0 {
		t.Fatalf("%d messages and %d transfers left by refused albums", n, m)
	}
}

func TestAnAlbumInADirectChatIsOffersAndOneMessageNamingThem(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	alice.befriend(t, bob)
	bob.befriend(t, alice)
	w.drain()
	cancelAll(t, alice)
	ctx := context.Background()
	m, err := alice.app.SendAlbum(ctx, bob.nodeHex(), pictures(t, 3), "с прогулки")
	if err != nil {
		t.Fatalf("SendAlbum: %v", err)
	}
	w.drain()
	tag := albumTag(t, m.Metadata).Album
	if m.Text != "с прогулки" || tag.NoCap || len(tag.Fids) != 3 {
		t.Fatalf("the album message: %q %+v", m.Text, tag)
	}
	for _, fid := range tag.Fids {
		until(t, "the offer to arrive", func() bool { _, err := bob.app.GetFileTransfer(fid); return err == nil })
	}
	if n := len(notesOf(alice)); n != 3 {
		t.Fatalf("%d offers", n)
	}
	bare, err := alice.app.SendAlbum(ctx, bob.nodeHex(), pictures(t, 2), "  ")
	if err != nil || bare.Text != "Альбом: 2" || !albumTag(t, bare.Metadata).Album.NoCap {
		t.Fatalf("without a caption: %q %q %v", bare.Text, bare.Metadata, err)
	}
	if _, err := alice.app.SendAlbum(ctx, bob.nodeHex(), pictures(t, app.MaxAlbum+1), ""); !errors.Is(err, app.ErrAlbumSize) {
		t.Fatalf("eleven: %v", err)
	}
	if n := len(notesOf(alice)); n != 5 {
		t.Fatalf("%d offers after a refused album", n)
	}
}

// brittle is the holder of shared files that refuses one of them.
type brittle struct {
	app.FileHolder
	adds, refuse int
}

func (b *brittle) Add(s files.Share) error {
	if b.adds++; b.adds == b.refuse {
		return errors.New("no room for another")
	}
	return b.FileHolder.Add(s)
}

func TestAnAlbumOfADirectChatThatCannotBeOfferedWholeLeavesNothing(t *testing.T) {
	var holders []*brittle
	groupWorldConfig = func(c *app.Config) {
		b := &brittle{FileHolder: c.Files, refuse: 3}
		holders = append(holders, b)
		c.Files = b
	}
	w, ns := newGroupWorld(t, 2)
	groupWorldConfig = nil
	alice, bob := ns[0], ns[1]
	alice.befriend(t, bob)
	bob.befriend(t, alice)
	w.drain()
	cancelAll(t, alice)
	if _, err := alice.app.SendAlbum(context.Background(), bob.nodeHex(), pictures(t, 3), "с прогулки"); err == nil {
		t.Fatal("an album with a file that could not be offered went")
	}
	for _, tr := range notesOf(alice) {
		if tr.State == app.FileOffered {
			t.Fatalf("an offer of the refused album is left: %+v", tr)
		}
	}
	alice.hold.mu.Lock()
	added, removed := len(alice.hold.added), len(alice.hold.removed)
	alice.hold.mu.Unlock()
	if added != 2 || removed < added {
		t.Fatalf("%d files shared, %d taken back", added, removed)
	}
	w.drain()
	if n := len(filesIn(t, alice, dm(bob.nodeHex()))); n != 0 {
		t.Fatalf("%d file messages", n)
	}
	page, err := alice.app.ChatHistory(context.Background(), dm(bob.nodeHex()), "", 50)
	if err != nil || len(page.Messages) != 0 {
		t.Fatalf("the chat holds %d messages (%v)", len(page.Messages), err)
	}
}

func TestAnAlbumPostedInAThreadStaysThere(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	cancelAll(t, bob)
	root, err := alice.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "тема"})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := bob.app.SendGroupAlbum(ctx, id, "", root.ID, pictures(t, 2), ""); err != nil {
		t.Fatalf("SendGroupAlbum: %v", err)
	}
	w.drain()
	th, err := alice.app.ChatThread(ctx, gref(id, ""), root.ID, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range th.Messages {
		if m.File != nil && m.Thread == root.ID {
			n++
		}
	}
	if n != 2 || len(filesIn(t, alice, gref(id, ""))) != 0 {
		t.Fatalf("%d files in the thread, %d in the channel", n, len(filesIn(t, alice, gref(id, ""))))
	}
}
