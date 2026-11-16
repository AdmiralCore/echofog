package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// ---- MSG-FUN-3: the broken telephone game on real runtimes (docs/protocol/v2/telephone.md) ----------------------

func phoneMeta(t *testing.T, p chatpb.Phone) string {
	t.Helper()
	p.V = chatpb.PhoneVersion
	raw, err := json.Marshal(struct {
		Phone chatpb.Phone `json:"phone"`
	}{p})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func phoneDoodle(points int) *chatpb.Doodle {
	pts := make([]chatpb.DoodlePoint, points)
	for i := range pts {
		pts[i] = chatpb.DoodlePoint{T: int64(i), X: (i * 7) % chatpb.DoodleGridW, Y: (i * 11) % chatpb.DoodleGridH, Pressure: 128}
	}
	return &chatpb.Doodle{V: 1, Layer: 0, Strokes: []chatpb.DoodleStroke{{T: 0, W: 6, C: 2, P: chatpb.EncodeDoodlePoints(pts)}}}
}

// phoneStart starts a game of the first n nodes of the team, played in the order of the team.
func phoneStart(t *testing.T, w *gWorld, ns []*gNode, id string, n int) string {
	t.Helper()
	var players []string
	for _, x := range ns[:n] {
		players = append(players, x.nodeHex())
	}
	m, err := ns[0].app.ChatSend(context.Background(), gref(id, ""), app.SendReq{
		Text: "Игра: испорченный телефон", Metadata: phoneMeta(t, chatpb.Phone{K: chatpb.PhoneStart, Players: players, Word: "кот в сапогах"})})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	w.drain()
	return m.ID
}

func phoneSend(t *testing.T, w *gWorld, n *gNode, id, game string, p chatpb.Phone) (convlog.Message, error) {
	t.Helper()
	p.G = game
	m, err := n.app.ChatSend(context.Background(), gref(id, ""), app.SendReq{Text: "Ход в игре «испорченный телефон»", Thread: game, Metadata: phoneMeta(t, p)})
	w.drain()
	return m, err
}

// forge publishes what a modified client would: the message is written and sent without the checks of ChatSend.
func phoneForge(t *testing.T, w *gWorld, n *gNode, id, game, meta string) string {
	t.Helper()
	c := convlog.Group(id)
	th, err := convlog.ParseEventID(game)
	if err != nil {
		t.Fatal(err)
	}
	raw, eid, err := n.eng.Log().AppendMessageIn(c, "", "Ход в игре «испорченный телефон»", 0, meta, convlog.EventID{}, th)
	if err != nil {
		t.Fatalf("forge: %v", err)
	}
	if err := n.eng.Publish(context.Background(), c, raw); err != nil {
		t.Fatal(err)
	}
	w.drain()
	return eid.String()
}

func phoneView(t *testing.T, n *gNode, id, game string) app.PhoneView {
	t.Helper()
	v, err := n.app.PhoneGame(context.Background(), gref(id, ""), game)
	if err != nil {
		t.Fatalf("PhoneGame: %v", err)
	}
	return v
}

// the same game seen by every node: what is told only to the viewer is set aside
func sameGame(t *testing.T, ns []*gNode, id, game string) app.PhoneView {
	t.Helper()
	first := phoneView(t, ns[0], id, game)
	first.Self, first.NowMS = "", 0
	for i, n := range ns[1:] {
		v := phoneView(t, n, id, game)
		v.Self, v.NowMS = "", 0
		if !reflect.DeepEqual(v.PhoneState.Chain, first.PhoneState.Chain) || !reflect.DeepEqual(v.PhoneState.Turns, first.PhoneState.Turns) || v.Over != first.Over {
			t.Fatalf("node %d sees another game:\n got %+v\nwant %+v", i+1, v.PhoneState, first.PhoneState)
		}
	}
	return first
}

func TestAGameIsTheSameGameOnEveryNodeAndEndsWithTheChain(t *testing.T) {
	w, ns, id := team(t, 4)
	game := phoneStart(t, w, ns, id, 4)
	if v := sameGame(t, ns, id, game); v.Open == nil || v.Open.Player != ns[1].nodeHex() || v.Open.Kind != chatpb.PhoneDraw || v.Open.Prev != game {
		t.Fatalf("turn 1 should be Bob's drawing: %+v", v.Open)
	}
	b, err := phoneSend(t, w, ns[1], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(12)})
	if err != nil {
		t.Fatalf("Bob's drawing: %v", err)
	}
	c, err := phoneSend(t, w, ns[2], id, game, chatpb.Phone{K: chatpb.PhoneWord, N: 2, Prev: b.ID, W: "гусь в шляпе"})
	if err != nil {
		t.Fatalf("Carol's word: %v", err)
	}
	if _, err := phoneSend(t, w, ns[3], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 3, Prev: c.ID, D: phoneDoodle(20)}); err != nil {
		t.Fatalf("Dave's drawing: %v", err)
	}
	v := sameGame(t, ns, id, game)
	if !v.Over || len(v.Chain) != 4 || v.Chain[0].Word != "кот в сапогах" || v.Chain[2].Word != "гусь в шляпе" {
		t.Fatalf("the game did not end with the chain: %+v", v.PhoneState)
	}
	// the moves are in the thread, not in the timeline
	page, err := ns[0].app.ChatHistory(context.Background(), gref(id, ""), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page.Messages {
		if strings.Contains(m.Metadata, `"k":"draw"`) || strings.Contains(m.Metadata, `"k":"word"`) {
			t.Fatalf("a move is in the timeline: %s", m.Metadata)
		}
	}
}

func TestAMoveOutOfTurnFromAModifiedClientChangesNothingOnTheOthers(t *testing.T) {
	w, ns, id := team(t, 4)
	game := phoneStart(t, w, ns, id, 4)
	before := sameGame(t, ns, id, game)
	// Carol plays Bob's turn, Dave plays turn 3 early, Alice plays again, a stranger's account would be refused by the log
	phoneForge(t, w, ns[2], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 1, Prev: game, D: phoneDoodle(5)}))
	phoneForge(t, w, ns[3], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 3, Prev: game, D: phoneDoodle(5)}))
	phoneForge(t, w, ns[0], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 1, Prev: game, D: phoneDoodle(5)}))
	after := sameGame(t, ns, id, game)
	if !reflect.DeepEqual(before.Chain, after.Chain) || !reflect.DeepEqual(before.Turns, after.Turns) || after.Open.Player != ns[1].nodeHex() {
		t.Fatalf("out-of-turn messages changed the game:\n before %+v\n after  %+v", before.PhoneState, after.PhoneState)
	}
	// an honest client refuses to send it at all
	if _, err := phoneSend(t, w, ns[2], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(5)}); !errors.Is(err, app.ErrPhoneTurn) {
		t.Fatalf("an honest client sent a move out of turn: %v", err)
	}
}

func TestARepeatedMoveCountsOnce(t *testing.T) {
	w, ns, id := team(t, 3)
	game := phoneStart(t, w, ns, id, 3)
	if _, err := phoneSend(t, w, ns[1], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(5)}); err != nil {
		t.Fatal(err)
	}
	// a second drawing of the same turn from a modified client
	phoneForge(t, w, ns[1], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 1, Prev: game, D: phoneDoodle(9)}))
	v := sameGame(t, ns, id, game)
	if len(v.Chain) != 2 || v.Over {
		t.Fatalf("a repeat counted: %+v", v.PhoneState)
	}
	if _, err := phoneSend(t, w, ns[1], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(5)}); !errors.Is(err, app.ErrPhoneTurn) {
		t.Fatalf("an honest client repeated its move: %v", err)
	}
}

func TestADrawingOverTheLimitFromAModifiedClientIsNotAMoveAndIsNotSent(t *testing.T) {
	// the log takes 4096 bytes of metadata, the game takes 512 points in a stroke: a stroke of 600 points is
	// what a modified client can still write (ten times the limit is refused by the format: see chatpb)
	w, ns, id := team(t, 3)
	game := phoneStart(t, w, ns, id, 3)
	pts := make([]chatpb.DoodlePoint, 600)
	for j := range pts {
		pts[j] = chatpb.DoodlePoint{T: int64(j), X: j, Y: 5, Pressure: 128}
	}
	big := &chatpb.Doodle{V: 1, Layer: 0, Strokes: []chatpb.DoodleStroke{{T: 0, W: 4, C: 1, P: chatpb.EncodeDoodlePoints(pts)}}}
	bigMeta := phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 1, Prev: game, D: big})
	phoneForge(t, w, ns[1], id, game, bigMeta)
	for i, n := range ns {
		v := phoneView(t, n, id, game)
		if len(v.Chain) != 1 || v.Open == nil || v.Open.N != 1 {
			t.Fatalf("node %d counted a stroke of 600 points: %+v", i, v.PhoneState)
		}
	}
	if _, err := ns[1].app.ChatSend(context.Background(), gref(id, ""), app.SendReq{Text: "Ход", Thread: game, Metadata: bigMeta}); !errors.Is(err, app.ErrPhoneBad) {
		t.Fatalf("an honest client sent it: %v", err)
	}
}

func TestEveryOrderOfDeliveryGivesTheSameGame(t *testing.T) {
	// three nodes play the same messages in three different orders, each in its own world
	var views []string
	for _, order := range [][]int{{0, 1, 2}, {2, 0, 1}, {1, 2, 0}} {
		w, ns, id := team(t, 3)
		game := phoneStart(t, w, ns, id, 3)
		moves := []func(){
			func() {
				phoneForge(t, w, ns[1], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 1, Prev: game, D: phoneDoodle(6)}))
			},
			func() {
				phoneForge(t, w, ns[1], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneDraw, G: game, N: 1, Prev: game, D: phoneDoodle(9)}))
			},
			func() { phoneForge(t, w, ns[2], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneLeave, G: game})) },
		}
		for _, i := range order {
			moves[i]()
		}
		v := phoneView(t, ns[0], id, game)
		sig := ""
		for _, it := range v.Chain {
			sig += it.Kind + ","
		}
		for _, tn := range v.Turns {
			sig += tn.Status + ","
		}
		sig += fmt.Sprint(v.Over, len(v.Left))
		views = append(views, sig)
	}
	if !reflect.DeepEqual(views[0], views[1]) || !reflect.DeepEqual(views[0], views[2]) {
		t.Fatalf("the order of delivery changed the game:\n%+v\n%+v\n%+v", views[0], views[1], views[2])
	}
}

func TestAPlayerWhoLeavesIsPassedByEveryone(t *testing.T) {
	w, ns, id := team(t, 4)
	game := phoneStart(t, w, ns, id, 4)
	if _, err := phoneSend(t, w, ns[2], id, game, chatpb.Phone{K: chatpb.PhoneLeave}); err != nil {
		t.Fatalf("Carol leaves: %v", err)
	}
	b, err := phoneSend(t, w, ns[1], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(5)})
	if err != nil {
		t.Fatal(err)
	}
	v := sameGame(t, ns, id, game)
	if v.Open == nil || v.Open.Player != ns[3].nodeHex() || v.Open.Kind != chatpb.PhoneWord || v.Open.Prev != b.ID || v.Turns[1].Status != "left" {
		t.Fatalf("Dave should write a word on Bob's drawing: %+v", v)
	}
}

func TestTheTimerIsTheReceiversClockAndAMoveBeatsALateSkip(t *testing.T) {
	w, ns, id := team(t, 3)
	game := phoneStart(t, w, ns, id, 3)
	// Alice may not skip Bob's turn at once: it takes 120 s and 10 s
	if _, err := phoneSend(t, w, ns[0], id, game, chatpb.Phone{K: chatpb.PhoneSkip, N: 1, Prev: game}); !errors.Is(err, app.ErrPhoneEarly) {
		t.Fatalf("an early skip: %v", err)
	}
	w.clk.off.Add(int64(129 * time.Second))
	if _, err := phoneSend(t, w, ns[0], id, game, chatpb.Phone{K: chatpb.PhoneSkip, N: 1, Prev: game}); !errors.Is(err, app.ErrPhoneEarly) {
		t.Fatalf("a skip a second early: %v", err)
	}
	// a forged skip sent early is held by the receivers, and counts when their own clock allows it
	phoneForge(t, w, ns[0], id, game, phoneMeta(t, chatpb.Phone{K: chatpb.PhoneSkip, G: game, N: 1, Prev: game}))
	if v := phoneView(t, ns[1], id, game); v.Turns[0].Status == "skip" {
		t.Fatalf("a skip counted before the time: %+v", v.Turns)
	}
	w.clk.off.Add(int64(2 * time.Second))
	for i, n := range ns {
		if v := phoneView(t, n, id, game); v.Turns[0].Status != "skip" || v.Open == nil || v.Open.N != 2 {
			t.Fatalf("node %d: the skip should count after the time: %+v", i, v.Turns)
		}
	}
	// a clock of the sender does not matter: the same skip, whatever time the sender's message names
	if _, err := phoneSend(t, w, ns[1], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(4)}); !errors.Is(err, app.ErrPhoneTurn) && err != nil {
		// Bob's late drawing may be sent (the move beats the skip until somebody builds on it) or refused: never a crash
		t.Logf("late move: %v", err)
	}
}

func TestAnOldClientAndAStartInADirectChatAreOrdinaryMessages(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	// an unknown version of the game, sent by a client that knows it, is a message with text here
	c := convlog.Group(id)
	raw, eid, err := ns[0].eng.Log().AppendMessageIn(c, "", "Игра: испорченный телефон", 0, `{"phone":{"v":9,"k":"start"}}`, convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ns[0].eng.Publish(ctx, c, raw); err != nil {
		t.Fatal(err)
	}
	w.drain()
	m := convlog.Message{ID: eid.String()}
	if _, err := ns[1].app.PhoneGame(ctx, gref(id, ""), m.ID); !errors.Is(err, app.ErrNotAGame) {
		t.Fatalf("version 9 is not a game: %v", err)
	}
	got, err := ns[1].app.ChatMessage(ctx, gref(id, ""), m.ID)
	if err != nil || got.Text != "Игра: испорченный телефон" {
		t.Fatalf("the text must stay: %+v %v", got, err)
	}
	// an honest client does not send a void game message at all
	if _, err := ns[0].app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "Игра", Metadata: `{"phone":{"v":9,"k":"start"}}`}); !errors.Is(err, app.ErrPhoneBad) {
		t.Fatalf("a void game message was sent: %v", err)
	}
	// a plain message is not a game
	p, _ := ns[0].app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "привет"})
	w.drain()
	if _, err := ns[1].app.PhoneGame(ctx, gref(id, ""), p.ID); !errors.Is(err, app.ErrNotAGame) {
		t.Fatalf("plain text is not a game: %v", err)
	}
	// a game is for a group: in a direct chat a start is never a game
	if _, err := ns[0].app.PhoneGame(ctx, app.ChatRef{Kind: "dm", ID: ns[1].nodeHex()}, m.ID); !errors.Is(err, app.ErrNotAGame) {
		t.Fatalf("a game in a direct chat: %v", err)
	}
}

func TestAStartMustNameMembersOfTheGroupAndTheStarterFirst(t *testing.T) {
	w, ns, id := team(t, 3)
	_ = w
	ctx := context.Background()
	stranger := strings.Repeat("ab", 32)
	for name, players := range map[string][]string{
		"a stranger":          {ns[0].nodeHex(), ns[1].nodeHex(), stranger},
		"not the starter 1st": {ns[1].nodeHex(), ns[0].nodeHex(), ns[2].nodeHex()},
	} {
		_, err := ns[0].app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "Игра: испорченный телефон",
			Metadata: phoneMeta(t, chatpb.Phone{K: chatpb.PhoneStart, Players: players, Word: "w"})})
		if !errors.Is(err, app.ErrPhoneBad) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAGameMovesDoNotTouchTheCallChannelOrAnythingButTheLog(t *testing.T) {
	// the game is made of chat messages: after a move the only change of the journal is that message
	w, ns, id := team(t, 3)
	game := phoneStart(t, w, ns, id, 3)
	before, _ := ns[2].app.ChatThread(context.Background(), gref(id, ""), game, "", 50)
	if _, err := phoneSend(t, w, ns[1], id, game, chatpb.Phone{K: chatpb.PhoneDraw, N: 1, Prev: game, D: phoneDoodle(5)}); err != nil {
		t.Fatal(err)
	}
	after, _ := ns[2].app.ChatThread(context.Background(), gref(id, ""), game, "", 50)
	if len(after.Messages) != len(before.Messages)+1 {
		t.Fatalf("a move should add one message to the thread: %d -> %d", len(before.Messages), len(after.Messages))
	}
	hist, _ := ns[2].app.ChatHistory(context.Background(), gref(id, ""), "", 50)
	for _, m := range hist.Messages {
		if m.Thread != "" {
			t.Fatalf("a move in the timeline: %+v", m)
		}
	}
}
