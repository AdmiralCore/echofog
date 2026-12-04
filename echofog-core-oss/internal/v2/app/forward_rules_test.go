package app_test

import (
	"context"
	"errors"
	"slices"
	"sort"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

func names[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Only the tone, an original drawing and the author's name travel with a forward (forward.md).
func TestAForwardCarriesOnlyTheToneTheDrawingAndTheAuthor(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for name, c := range map[string]struct {
		src    string
		keys   []string
		doodle []string
	}{
		"unknown members and a mark with more than a name": {
			src:  `{"tone":"shout","later":{"k":1},"fwd":{"from":"Аня","chat":"fog_grp2_x","msg":"aa"}}`,
			keys: []string{"fwd", "tone"}},
		"a tone that is no string": {src: `{"tone":{"base":"x"}}`, keys: []string{"fwd"}},
		"an original drawing": {
			src:  `{"doodle":{"v":1,"layer":0,"base":"00112233445566778899aabbccddeeff","extra":"x","strokes":[]}}`,
			keys: []string{"doodle", "fwd"}, doodle: []string{"layer", "strokes", "v"}},
	} {
		src := post(t, w, alice, gref(g1, ""), name, c.src)
		got, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, ""))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		w.drain()
		m := meta(t, got.Metadata)
		if !slices.Equal(names(m), c.keys) {
			t.Errorf("%s: members %v, want %v (%s)", name, names(m), c.keys, got.Metadata)
		}
		if mark := meta(t, string(m["fwd"])); !slices.Equal(names(mark), []string{"from"}) {
			t.Errorf("%s: the mark is %s", name, m["fwd"])
		}
		if c.doodle != nil {
			if d := meta(t, string(m["doodle"])); !slices.Equal(names(d), c.doodle) {
				t.Errorf("%s: the drawing is %s", name, m["doodle"])
			}
		}
	}
}

func TestALayerAFileDrawingAVoiceAndAMoveAreNotForwarded(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for name, md := range map[string]string{
		"a layer":                  `{"doodle":{"v":1,"layer":1,"base":"00112233445566778899aabbccddeeff","strokes":[]}}`,
		"a drawing that is a file": `{"doodle":{"v":1,"layer":0,"ref":{"id":"00","name":"d.fogd","size":1,"root":"00"}}}`,
		"a drawing that is no one": `{"doodle":"x"}`,
		"a voice message":          `{"voice":{"ms":1000}}`,
	} {
		src := post(t, w, alice, gref(g1, ""), name, md)
		if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, "")); !errors.Is(err, app.ErrCannotForward) {
			t.Errorf("%s: %v, want ErrCannotForward", name, err)
		}
	}
	game := phoneStart(t, w, ns, g1, 3)
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), game, gref(g2, "")); !errors.Is(err, app.ErrCannotForward) {
		t.Errorf("a move of the telephone game: %v, want ErrCannotForward", err)
	}
	if n := len(said(t, bob, gref(g2, ""))); n != 0 {
		t.Fatalf("%d messages after refused forwards", n)
	}
}

func TestAServiceMessageAndAWithheldOneAreNotForwarded(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	settle(t, ns[:2])
	lookWithFile(t, w, alice, g1, pngBytes(5000))
	var silent string
	for _, m := range history(t, bob, gref(g1, "")) {
		if m.Silent {
			silent = m.ID
		}
	}
	if silent == "" {
		t.Fatal("no service message with a file")
	}
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), silent, gref(g2, "")); !errors.Is(err, app.ErrCannotForward) {
		t.Errorf("a service message: %v, want ErrCannotForward", err)
	}

	// a message that arrives without its body is withheld
	var raw []byte
	w.mu.Lock()
	w.drop = func(l gLetter) bool {
		if l.to == bob.node && len(l.pm.GetConvEvent()) > 0 {
			raw = l.pm.GetConvEvent()
			return true
		}
		return false
	}
	w.mu.Unlock()
	sent := send(t, alice, gref(g1, ""), "без тела")
	w.drain()
	w.mu.Lock()
	w.drop = nil
	w.mu.Unlock()
	e, _, err := convlog.Decode(raw)
	if err != nil {
		t.Fatalf("no event on the way to bob: %v", err)
	}
	bare, err := convlog.Encode(convlog.Strip(e))
	if err != nil {
		t.Fatal(err)
	}
	bob.app.OnIncoming(ctx, alice.node, proto.Clone(&chatpb.PersonalMessageProto{ConvEvent: bare}).(*chatpb.PersonalMessageProto))
	m, err := bob.app.ChatMessage(ctx, gref(g1, ""), sent.ID)
	if err != nil || !m.Withheld {
		t.Fatalf("the stand: %+v %v", m, err)
	}
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), sent.ID, gref(g2, "")); !errors.Is(err, app.ErrCannotForward) {
		t.Errorf("a withheld message: %v, want ErrCannotForward", err)
	}
}

// aFileBobHolds posts a file of alice in g1 that bob has downloaded.
func aFileBobHolds(t *testing.T, w *gWorld, alice, bob *gNode, g1 string) convlog.Message {
	t.Helper()
	path, _ := writeTemp(t, 700)
	tr, err := alice.app.SendGroupFile(context.Background(), g1, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(tr.ID) })
	w.drain()
	accepted(t, bob, tr.ID)
	return lastSaid(t, bob, gref(g1, ""), "план.bin")
}

func TestAForwardedFileObeysTheRightsSlowModeAndTimeoutOfTheTarget(t *testing.T) {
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
	src := aFileBobHolds(t, w, alice, bob, g1)
	forward := func(channel string) error {
		got, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, gref(g2, channel))
		if err == nil && got.File != nil {
			t.Cleanup(func() { _ = bob.app.CancelFile(got.File.ID) })
		}
		w.drain()
		return err
	}
	if err := forward(news.ID); !errors.Is(err, app.ErrNoRight) {
		t.Errorf("a file into a channel only the managers write to: %v, want ErrNoRight", err)
	}
	if err := forward(slow.ID); err != nil {
		t.Fatalf("the first file into a slow channel: %v", err)
	}
	var se *app.SlowModeError
	if err := forward(slow.ID); !errors.As(err, &se) {
		t.Errorf("a second file sooner than the term: %v", err)
	}
	if n := len(said(t, bob, gref(g2, slow.ID))); n != 1 {
		t.Errorf("%d files in the slow channel, want 1", n)
	}
	if err := alice.app.GroupTimeout(ctx, g2, bob.nodeHex(), 10); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := forward(""); !errors.Is(err, app.ErrNoRight) {
		t.Errorf("a file through a timeout: %v, want ErrNoRight", err)
	}
	if n := len(said(t, bob, gref(g2, news.ID))) + len(said(t, bob, gref(g2, ""))); n != 0 {
		t.Errorf("%d messages where bob may not write", n)
	}
}

// The right to post is asked before the file on the device is opened.
func TestAForwardWithoutTheRightIsRefusedBeforeTheFileIsRead(t *testing.T) {
	w, ns, g1, g2 := two(t)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	news, err := alice.app.GroupChannelSave(ctx, g2, convlog.ChannelSpec{Name: "новости", ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	path, _ := writeTemp(t, 700)
	tr, err := bob.app.SendGroupFile(ctx, g1, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bob.app.CancelFile(tr.ID) })
	w.drain()
	own := lastSaid(t, bob, gref(g1, ""), "план.bin")
	changeFile(t, path)
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), own.ID, gref(g2, news.ID)); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("%v, want ErrNoRight", err)
	}
}

func TestNoFileOfferGoesToABlockedContactAndAFailedFileLeavesNoCaption(t *testing.T) {
	w, ns, g1, _ := two(t)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	bob.befriend(t, carol)
	carol.befriend(t, bob)
	src := aFileBobHolds(t, w, alice, bob, g1)
	dm := app.ChatRef{Kind: "dm", ID: carol.nodeHex()}

	bob.hold.failWith(errors.New("no room to share"))
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, dm); err == nil {
		t.Fatal("a forward whose file could not be shared succeeded")
	}
	w.drain()
	if n := len(said(t, bob, dm)); n != 0 {
		t.Fatalf("%d captions of a file that never went", n)
	}
	bob.hold.failWith(nil)
	got, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, dm)
	if err != nil {
		t.Fatalf("the repeat: %v", err)
	}
	w.drain()
	l, err := bob.app.ListFileTransfers(carol.nodeHex())
	if err != nil || len(l) != 1 {
		t.Fatalf("transfers after the repeat: %+v %v", l, err)
	}
	t.Cleanup(func() { _ = bob.app.CancelFile(l[0].ID) })
	if n := len(said(t, bob, dm)); n != 1 || got.ID == "" {
		t.Fatalf("%d captions after the repeat", n)
	}

	if err := bob.app.Block(carol.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	offers := w.fileOffers
	w.mu.Unlock()
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, dm); err == nil {
		t.Fatal("a forward went to a blocked contact")
	}
	w.drain()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fileOffers != offers {
		t.Fatalf("%d file offers went to a blocked contact", w.fileOffers-offers)
	}
}
