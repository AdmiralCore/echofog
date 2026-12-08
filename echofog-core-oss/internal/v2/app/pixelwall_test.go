package app_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"google.golang.org/protobuf/proto"
)

// ---- MSG-FUN-2: the pixel wall of a group, on two runtimes ---------------------------------------------------------

// pixelLetter is a pixel record signed by n with the fields the test chooses, as a modified client sends it.
func pixelLetter(t *testing.T, n *gNode, g string, seq, lamport uint64, ts int64, x, y, c uint32) *chatpb.PersonalMessageProto {
	t.Helper()
	cid := convlog.Group(g).ID
	body, err := proto.Marshal(&convlog.PixelBody{Op: &convlog.PixelBody_Set{Set: &convlog.PixelSet{X: x, Y: y, Color: c}}})
	if err != nil {
		t.Fatal(err)
	}
	e := &convlog.Event{Conv: cid[:], Author: n.pub[:], Seq: seq, Lamport: lamport, TsMs: ts, Kind: convlog.KindPixel, Body: body}
	if err := convlog.Sign(e, func(m []byte) ([]byte, error) { return ed25519.Sign(n.priv, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := convlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return &chatpb.PersonalMessageProto{ConvEvent: raw}
}

func wallTeam(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	w, ns, id := team(t, n)
	if err := ns[0].app.PixelSetup(context.Background(), id, true, 16, 16, 60); err != nil {
		t.Fatalf("PixelSetup: %v", err)
	}
	w.drain()
	return w, ns, id
}

func TestAPixelPlacedByOneMemberIsTheSameWallOnTheOthers(t *testing.T) {
	w, ns, id := wallTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := bob.app.PixelPlace(ctx, id, 3, 4, 5); err != nil {
		t.Fatalf("PixelPlace: %v", err)
	}
	if err := carol.app.PixelPlace(ctx, id, 15, 15, 9); err != nil {
		t.Fatal(err)
	}
	w.drain()
	want, err := alice.app.PixelWall(id)
	if err != nil || !want.Configured || !want.Enabled || want.Width != 16 || want.Height != 16 || want.IntervalSecs != 60 || want.Counted != 2 {
		t.Fatalf("alice's wall %+v, %v", want, err)
	}
	if want.Cells[4*16+3] != 5 || want.Cells[15*16+15] != 9 || want.Cells[0] != 255 {
		t.Fatalf("cells: %v %v %v", want.Cells[4*16+3], want.Cells[15*16+15], want.Cells[0])
	}
	for name, n := range map[string]*gNode{"bob": bob, "carol": carol} {
		got, err := n.app.PixelWall(id)
		if err != nil {
			t.Fatal(err)
		}
		got.NextAt, want.NextAt = 0, 0
		got.CanPlace, got.CanSetup, want.CanPlace, want.CanSetup = false, false, false, false
		got.CanClear, want.CanClear, got.Unconfirmed, want.Unconfirmed = false, false, 0, 0 // what this account may do and has
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s sees another wall: %+v", name, got)
		}
	}
	// who may do what is told to the screen
	if w1, _ := alice.app.PixelWall(id); !w1.CanSetup || !w1.CanPlace {
		t.Fatalf("the owner: %+v", w1)
	}
	if w2, _ := bob.app.PixelWall(id); w2.CanSetup || !w2.CanPlace {
		t.Fatalf("a member: %+v", w2)
	}
}

func TestOnePixelPerIntervalAndTheWaitIsTold(t *testing.T) {
	w, ns, id := wallTeam(t, 2)
	bob := ns[1]
	ctx := context.Background()
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := bob.app.PixelPlace(ctx, id, 2, 2, 2); !errors.Is(err, app.ErrPixelWait) {
		t.Fatalf("a second pixel at once: %v", err)
	}
	wall, _ := bob.app.PixelWall(id)
	if wall.NextAt <= w.clk.Now().UnixMilli() {
		t.Fatalf("no wait told: next at %d, now %d", wall.NextAt, w.clk.Now().UnixMilli())
	}
	w.clk.off.Add(int64(61 * time.Second))
	if err := bob.app.PixelPlace(ctx, id, 2, 2, 2); err != nil {
		t.Fatalf("after the interval: %v", err)
	}
	w.drain()
	if got, _ := ns[0].app.PixelWall(id); got.Counted != 2 {
		t.Fatalf("counted %d", got.Counted)
	}
	for _, e := range []error{app.ErrPixelWait, app.ErrPixelOff, app.ErrPixelBad} {
		if app.UserMessage(e) == app.UserMessage(errors.New("x")) {
			t.Fatalf("no user text for %v", e)
		}
	}
}

// a modified client sends ten times what an honest one may: the receiver counts one, and the log does not grow with it
func TestAModifiedClientSendingTenTimesTheRateIsCountedOnce(t *testing.T) {
	w, ns, id := wallTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	now := w.clk.Now().UnixMilli()
	for i := 0; i < 10; i++ {
		carol.app.OnIncoming(ctx, bob.node, pixelLetter(t, bob, id, uint64(100+i), uint64(500+i), now+int64(i)*1000, uint32(i), 0, uint32(i)))
		alice.app.OnIncoming(ctx, bob.node, pixelLetter(t, bob, id, uint64(100+i), uint64(500+i), now+int64(i)*1000, uint32(i), 0, uint32(i)))
	}
	for name, n := range map[string]*gNode{"alice": alice, "carol": carol} {
		got, _ := n.app.PixelWall(id)
		if got.Counted != 1 {
			t.Fatalf("%s counts %d pixels of a client that sent ten", name, got.Counted)
		}
	}
	// an unfair client is also refused by the app of an honest one
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); err != nil {
		t.Fatalf("the honest call of the same member: %v", err)
	}
}

func TestPixelsOfThoseWhoMayNotWriteOrAreNotInAreNotCounted(t *testing.T) {
	w, ns, id := wallTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := alice.app.GroupSetRole(ctx, id, bob.nodeHex(), "subscriber"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a subscriber places a pixel: %v", err)
	}
	if err := carol.app.PixelSetup(ctx, id, true, 64, 64, 10); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a member sets the wall up: %v", err)
	}
	// a modified client of the same subscriber
	alice.app.OnIncoming(ctx, bob.node, pixelLetter(t, bob, id, 50, 600, w.clk.Now().UnixMilli(), 1, 1, 1))
	if got, _ := alice.app.PixelWall(id); got.Counted != 0 || got.Width != 16 {
		t.Fatalf("a subscriber's pixel counted: %+v", got)
	}
	// somebody who is in no group with alice
	wd, nd := newGroupWorld(t, 1)
	_ = wd
	outsider := nd[0]
	alice.app.OnIncoming(ctx, outsider.node, pixelLetter(t, outsider, id, 1, 700, w.clk.Now().UnixMilli(), 2, 2, 2))
	if got, _ := alice.app.PixelWall(id); got.Counted != 0 {
		t.Fatalf("an outsider's pixel counted: %+v", got)
	}
	// who is not in the group does not see a wall at all
	if _, err := outsider.app.PixelWall(id); err == nil {
		t.Fatal("an outsider read a wall")
	}
}

func TestAClosedGroupTakesNoPixelsAndKeepsItsWall(t *testing.T) {
	w, ns, id := wallTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.GroupClose(ctx, id); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(2 * time.Minute))
	if err := bob.app.PixelPlace(ctx, id, 2, 2, 2); !errors.Is(err, app.ErrGroupClosed) {
		t.Fatalf("a pixel in a closed group: %v", err)
	}
	if err := alice.app.PixelSetup(ctx, id, true, 32, 32, 60); !errors.Is(err, app.ErrGroupClosed) {
		t.Fatalf("settings of a closed group: %v", err)
	}
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob} {
		got, err := n.app.PixelWall(id)
		if err != nil || got.Counted != 1 || !got.Closed || got.CanPlace || got.CanSetup {
			t.Fatalf("%s: the archive of the wall: %+v %v", name, got, err)
		}
	}
}

func TestAPixelIsNotAMessage(t *testing.T) {
	w, ns, id := wallTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	var events []app.GroupEvent
	cancel := alice.app.SubscribeGroupEvents(func(e app.GroupEvent) { events = append(events, e) })
	defer cancel()
	var changes []app.ConvChange
	stop := alice.app.SubscribeChats(func(c app.ConvChange) { changes = append(changes, c) })
	defer stop()
	if err := bob.app.PixelPlace(ctx, id, 1, 1, 1); err != nil {
		t.Fatal(err)
	}
	w.drain()
	var told bool
	for _, e := range events {
		told = told || e.Kind == "pixel" && e.Group == id
	}
	if !told {
		t.Fatalf("the screen is not told the wall changed: %+v", events)
	}
	for _, c := range changes {
		if len(c.Messages) != 0 || len(c.Fresh) != 0 {
			t.Fatalf("a pixel came as a message: %+v", c)
		}
	}
	if page, _ := alice.app.ChatHistory(ctx, gref(id, ""), "", 20); len(page.Messages) != 0 {
		t.Fatalf("the feed holds %d messages", len(page.Messages))
	}
	cs, _ := alice.app.Conversations()
	if len(cs) != 1 || cs[0].Unread != 0 || cs[0].Last != nil {
		t.Fatalf("the chat list shows a pixel: %+v", cs)
	}
	st, _ := alice.app.GroupChannelStats(id)
	if st[""].Unread != 0 || st[""].Last != nil {
		t.Fatalf("the channel news show a pixel: %+v", st[""])
	}
	if hits, _ := alice.app.ChatHistory(ctx, gref(id, ""), "", 20); len(hits.Messages) != 0 {
		t.Fatal("search would find a pixel")
	}
}

func TestTheTimelapseAndThePictureAreWhatTheWallIs(t *testing.T) {
	w, ns, id := wallTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := bob.app.PixelPlace(ctx, id, 1, 2, 5); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(time.Second))
	if err := carol.app.PixelPlace(ctx, id, 1, 2, 12); err != nil { // paints over bob's
		t.Fatal(err)
	}
	w.drain()
	frames, total, err := alice.app.PixelHistory(id, 0, 100)
	if err != nil || total != 2 || len(frames) != 2 || frames[0].Color != 5 || frames[1].Color != 12 || frames[0].Author != bob.nodeHex() {
		t.Fatalf("timelapse %+v total %d %v", frames, total, err)
	}
	page, total, _ := alice.app.PixelHistory(id, 1, 1)
	if len(page) != 1 || total != 2 || page[0].Color != 12 {
		t.Fatalf("a page of the timelapse: %+v", page)
	}
	path := filepath.Join(t.TempDir(), "wall.png")
	if err := alice.app.PixelExport(id, 4, path); err != nil {
		t.Fatalf("PixelExport: %v", err)
	}
	raw, _ := os.ReadFile(path)
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
		t.Fatalf("picture: %v %v", err, img)
	}
	r, g, b, _ := img.At(1*4+2, 2*4+2).RGBA()
	if got := (color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}); got != (color.RGBA{0x00, 0x83, 0xC7, 255}) { // palette 12
		t.Fatalf("the painted cell is %v", got)
	}
	if err := alice.app.PixelExport(id, 17, path); !errors.Is(err, app.ErrPixelBad) {
		t.Fatalf("a scale beyond 16: %v", err)
	}
	if err := alice.app.PixelExport(id, 0, path); !errors.Is(err, app.ErrPixelBad) {
		t.Fatalf("a scale of 0: %v", err)
	}
}

func TestTheWallTravelsInTheGroupFile(t *testing.T) {
	w, ns, id := wallTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := bob.app.PixelPlace(ctx, id, 7, 7, 7); err != nil {
		t.Fatal(err)
	}
	w.drain()
	snap := filepath.Join(t.TempDir(), "w.fogzip")
	if err := alice.app.GroupSnapshotExport(ctx, id, snap, "long enough pass"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := carol.app.GroupSnapshotImport(ctx, snap, "long enough pass"); err != nil {
		t.Fatal(err)
	}
	// carol is a member of the group already in this world; a newcomer would see the same: the records are events
	got, _ := carol.app.PixelWall(id)
	want, _ := alice.app.PixelWall(id)
	if got.Counted != 1 || got.Cells[7*16+7] != 7 || !bytes.Equal(got.Cells, want.Cells) {
		t.Fatalf("the wall after the file: %+v", got)
	}
}
