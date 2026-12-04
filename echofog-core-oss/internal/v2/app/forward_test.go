package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// changeFile puts other bytes where a shared file was.
func changeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("другое содержимое"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// two makes a team of three in a private space and a second space of its first two members.
func two(t *testing.T) (*gWorld, []*gNode, string, string) {
	t.Helper()
	w, ns, g1 := team(t, 3)
	ctx := context.Background()
	g2, err := ns[0].app.CreateGroup(ctx, "Другая", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := ns[0].app.GroupInviteCreate(ctx, g2.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ns[1].app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	return w, ns, g1, g2.ID
}

func post(t *testing.T, w *gWorld, n *gNode, ref app.ChatRef, text, meta string) convlog.Message {
	t.Helper()
	m, err := n.app.ChatSend(context.Background(), ref, app.SendReq{Text: text, Metadata: meta})
	if err != nil {
		t.Fatalf("ChatSend: %v", err)
	}
	w.drain()
	return m
}

func history(t *testing.T, n *gNode, ref app.ChatRef) []convlog.Message {
	t.Helper()
	p, err := n.app.ChatHistory(context.Background(), ref, "", 50)
	if err != nil {
		t.Fatalf("ChatHistory: %v", err)
	}
	return p.Messages
}

// said is the messages of a chat that people wrote.
func said(t *testing.T, n *gNode, ref app.ChatRef) []convlog.Message {
	t.Helper()
	var out []convlog.Message
	for _, m := range history(t, n, ref) {
		if m.Kind != "system" {
			out = append(out, m)
		}
	}
	return out
}

func lastSaid(t *testing.T, n *gNode, ref app.ChatRef, text string) convlog.Message {
	t.Helper()
	for _, m := range said(t, n, ref) {
		if m.Text == text {
			return m
		}
	}
	t.Fatalf("no message %q in %+v", text, said(t, n, ref))
	return convlog.Message{}
}

func meta(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("metadata %q: %v", s, err)
	}
	return m
}

func fromOf(t *testing.T, s string) string {
	t.Helper()
	var f struct {
		From string `json:"from"`
	}
	if err := json.Unmarshal(meta(t, s)["fwd"], &f); err != nil {
		t.Fatalf("no forward mark in %q: %v", s, err)
	}
	return f.From
}

func TestAForwardKeepsTextAndMetadataAndNamesTheAuthorButNotTheSource(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.SetOwnProfile(ctx, "Аня", nil); err != nil {
		t.Fatal(err)
	}
	w.published()
	src := post(t, w, alice, gref(g1, ""), "привет", `{"tone":"shout","later":{"k":1}}`)

	got, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, ""))
	if err != nil {
		t.Fatalf("ChatForward: %v", err)
	}
	w.drain()
	there := lastSaid(t, alice, gref(g2, ""), "привет")
	if there.ID != got.ID || there.Mine {
		t.Fatalf("at the other member: %+v, forwarded %+v", there, got)
	}
	m := meta(t, there.Metadata)
	if string(m["tone"]) != `"shout"` || m["later"] != nil {
		t.Fatalf("the metadata is not kept: %q", there.Metadata)
	}
	if from := fromOf(t, there.Metadata); from != "Аня" {
		t.Fatalf("forwarded from %q, want the author's name", from)
	}
	all := there.Metadata + there.Text
	if strings.Contains(all, g1) || strings.Contains(all, src.ID) || strings.Contains(all, "Команда") {
		t.Fatalf("the forward points at the private source chat: %q", all)
	}
}

func TestAnAuthorWithoutANameIsAShortIDAndAForwardOfAForwardKeepsTheFirstAuthor(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	src := post(t, w, alice, gref(g1, ""), "без имени", "")
	once, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, ""))
	if err != nil {
		t.Fatalf("ChatForward: %v", err)
	}
	w.drain()
	if from := fromOf(t, once.Metadata); from != alice.nodeHex()[:8] {
		t.Fatalf("forwarded from %q, want the short ID %q", from, alice.nodeHex()[:8])
	}
	if err := bob.app.SetOwnProfile(ctx, "Боря", nil); err != nil {
		t.Fatal(err)
	}
	w.drain()
	again, err := bob.app.ChatForward(ctx, gref(g2, ""), once.ID, gref(g1, ""))
	if err != nil {
		t.Fatalf("a forward of a forward: %v", err)
	}
	if from := fromOf(t, again.Metadata); from != alice.nodeHex()[:8] {
		t.Fatalf("the second forward is from %q, want the first author", from)
	}
}

func TestAForwardObeysTheRightsSlowModeAndTimeoutOfTheTarget(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	news, err := alice.app.GroupChannelSave(ctx, g2, convlog.ChannelSpec{Name: "новости", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	slow, err := alice.app.GroupChannelSave(ctx, g2, convlog.ChannelSpec{Name: "медленный", SlowSecs: 60})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	src := post(t, w, alice, gref(g1, ""), "объявление", "")
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, news.ID)); err == nil {
		t.Fatal("a forward went into a channel only the managers write to")
	}
	if n := len(said(t, bob, gref(g2, news.ID))); n != 0 {
		t.Fatalf("%d messages in the closed channel", n)
	}
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, slow.ID)); err != nil {
		t.Fatalf("the first forward into a slow channel: %v", err)
	}
	var se *app.SlowModeError
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, slow.ID)); !errors.As(err, &se) {
		t.Fatalf("a second forward sooner than the term: %v", err)
	}
	if err := alice.app.GroupTimeout(ctx, g2, bob.nodeHex(), 10); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, "")); err == nil {
		t.Fatal("a forward went through a timeout")
	}
}

func TestWhatCannotBeForwardedIsRefused(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	gone := post(t, w, alice, gref(g1, ""), "лишнее", "")
	if err := alice.app.ChatDelete(ctx, gref(g1, ""), gone.ID); err != nil {
		t.Fatal(err)
	}
	call := post(t, w, alice, gref(g1, ""), "звонок", "fogcall2:{}")
	odd := post(t, w, alice, gref(g1, ""), "не объект", `[1]`)
	// a drawing that fills its budget leaves no room for the mark: refused, never sent as bare text
	full := post(t, w, alice, gref(g1, ""), "Рисунок",
		`{"doodle":{"v":1,"layer":0,"strokes":["`+strings.Repeat("a", 4040)+`"]}}`)
	w.drain()
	before := len(said(t, bob, gref(g2, "")))
	for name, c := range map[string]struct {
		id   string
		want error
	}{"deleted": {gone.ID, app.ErrCannotForward}, "a call": {call.ID, app.ErrCannotForward},
		"metadata that is no object": {odd.ID, app.ErrCannotForward}, "a full drawing": {full.ID, app.ErrForwardTooBig}} {
		if _, err := bob.app.ChatForward(ctx, gref(g1, ""), c.id, gref(g2, "")); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if n := len(said(t, bob, gref(g2, ""))); n != before {
		t.Fatalf("a refused forward wrote a message: %d, was %d", n, before)
	}
}

func TestAForwardedFileIsSentFromTheLocalCopy(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	path, data := writeTemp(t, 5000)
	tr, err := alice.app.SendGroupFile(ctx, g1, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(tr.ID) })
	w.drain()
	src := lastSaid(t, bob, gref(g1, ""), "план.bin")

	// not here yet: nothing is fetched and nothing is written
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, "")); !errors.Is(err, app.ErrForwardNotLocal) {
		t.Fatalf("a file that is not here: %v", err)
	}
	if n := len(said(t, bob, gref(g2, ""))); n != 0 {
		t.Fatalf("%d messages after a refused forward", n)
	}
	accepted(t, bob, tr.ID)
	in := len(incoming(bob))

	got, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, ""))
	if err != nil {
		t.Fatalf("ChatForward: %v", err)
	}
	if got.File != nil {
		t.Cleanup(func() { _ = bob.app.CancelFile(got.File.ID) })
	}
	w.drain()
	if got.File == nil || got.File.Root != src.File.Root || got.File.Name != "план.bin" || got.File.Size != int64(len(data)) {
		t.Fatalf("forwarded file %+v, source %+v", got.File, src.File)
	}
	if fromOf(t, got.Metadata) != alice.nodeHex()[:8] {
		t.Fatalf("mark %q", got.Metadata)
	}
	if len(incoming(bob)) != in {
		t.Fatal("the forward made a new download")
	}
	there := lastSaid(t, alice, gref(g2, ""), "план.bin")
	if there.File == nil || there.File.ID != got.File.ID {
		t.Fatalf("at the other member: %+v", there)
	}

	// the author's own source changed on disk: other bytes never go out under the old message
	changeFile(t, path)
	own := lastSaid(t, alice, gref(g1, ""), "план.bin")
	if _, err := alice.app.ChatForward(ctx, gref(g1, ""), own.ID, gref(g2, "")); !errors.Is(err, app.ErrForwardNotLocal) {
		t.Fatalf("a changed source: %v", err)
	}
}

func TestAFileForwardedToAContactGoesWithTheMarkedCaption(t *testing.T) {
	w, ns, g1, _ := two(t)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	bob.befriend(t, carol)
	carol.befriend(t, bob)
	path, _ := writeTemp(t, 700)
	tr, err := alice.app.SendGroupFile(ctx, g1, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(tr.ID) })
	w.drain()
	accepted(t, bob, tr.ID)
	src := lastSaid(t, bob, gref(g1, ""), "план.bin")
	dm := app.ChatRef{Kind: "dm", ID: carol.nodeHex()}

	got, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, dm)
	if err != nil {
		t.Fatalf("ChatForward: %v", err)
	}
	if fromOf(t, got.Metadata) != alice.nodeHex()[:8] || got.Text != "план.bin" {
		t.Fatalf("the caption %+v", got)
	}
	l, err := bob.app.ListFileTransfers(carol.nodeHex())
	if err != nil || len(l) != 1 || l[0].Dir != app.DirOut || l[0].Name != "план.bin" {
		t.Fatalf("the file offer: %+v %v", l, err)
	}
	t.Cleanup(func() { _ = bob.app.CancelFile(l[0].ID) })
	w.drain()
}
