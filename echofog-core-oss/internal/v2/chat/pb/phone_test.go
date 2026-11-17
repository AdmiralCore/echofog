package chatpb

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The tests of docs/protocol/v2/telephone.md. They speak the way a receiver does: messages in,
// state out. The senders are "modified clients" whenever a test says so: nothing here trusts them.

func node(c byte) string { return strings.Repeat(string("0123456789abcdef"[c]), 64) }

var (
	pA, pB, pC, pD = node(1), node(2), node(3), node(4)
)

func eid(n int) string { return fmt.Sprintf("%032x", n) }

func metaOf(t *testing.T, p Phone) string {
	t.Helper()
	p.V = PhoneVersion
	raw, err := json.Marshal(struct {
		Phone Phone `json:"phone"`
	}{p})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func parsed(t *testing.T, id int, author string, p Phone) PhoneEntry {
	t.Helper()
	got, ok, err := ParsePhoneMetadata(metaOf(t, p))
	if err != nil || !ok {
		t.Fatalf("message %d (%s) should be a game message: ok=%v err=%v", id, p.K, ok, err)
	}
	return PhoneEntry{ID: eid(id), Author: author, P: got}
}

func gameStart(t *testing.T) PhoneEntry {
	return parsed(t, 1, pA, Phone{K: PhoneStart, Players: []string{pA, pB, pC, pD}, Word: "cat in boots"})
}

func drawing(t *testing.T) *Doodle {
	return &Doodle{V: DoodleVersion, Layer: 0, Strokes: []DoodleStroke{{T: 0, W: 6, C: 2, Tool: "pen", P: EncodeDoodlePoints(doodlePoints(8))}}}
}

func draw(t *testing.T, id int, author string, n int, prev string) PhoneEntry {
	return parsed(t, id, author, Phone{K: PhoneDraw, G: eid(1), N: n, Prev: prev, D: drawing(t)})
}

func word(t *testing.T, id int, author string, n int, prev, w string) PhoneEntry {
	return parsed(t, id, author, Phone{K: PhoneWord, G: eid(1), N: n, Prev: prev, W: w})
}

func skip(t *testing.T, id int, author string, n int, prev string) PhoneEntry {
	return parsed(t, id, author, Phone{K: PhoneSkip, G: eid(1), N: n, Prev: prev})
}

func leave(t *testing.T, id int, author string) PhoneEntry {
	return parsed(t, id, author, Phone{K: PhoneLeave, G: eid(1)})
}

// resolve is the judge with a clock that never lets a skip of another player count, unless a test gives it one.
func resolve(t *testing.T, entries ...PhoneEntry) PhoneState {
	t.Helper()
	st, err := ResolvePhone(gameStart(t), entries, 1000, func(string) (int64, bool) { return 1000, true })
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func chainWords(st PhoneState) []string {
	var out []string
	for _, it := range st.Chain {
		if it.Doodle != nil {
			out = append(out, "<"+it.Author[:1]+">")
		} else {
			out = append(out, it.Word)
		}
	}
	return out
}

func TestAnOldClientAndAVoidMessageAreOrdinaryText(t *testing.T) {
	for _, meta := range []string{"", "hello", `{"tone":"joy"}`, `{"phone":null}`, `{"other":1}`} {
		if p, ok, err := ParsePhoneMetadata(meta); p != nil || ok || err != nil {
			t.Fatalf("%q must be plain text, not an error: %v %v %v", meta, p, ok, err)
		}
	}
	// a drawing wins over a game member: the message is read as a drawing
	both := `{"doodle":{"v":1,"layer":0},"phone":{"v":1,"k":"leave","g":"` + eid(1) + `"}}`
	if _, ok, err := ParsePhoneMetadata(both); ok || err != nil {
		t.Fatalf("doodle and phone together: ok=%v err=%v", ok, err)
	}
	void := []string{
		`{"phone":{"v":2,"k":"start"}}`,
		`{"phone":{"v":1,"k":"fly"}}`,
		`{"phone":[]}`,
		`{"phone":{"v":1,"k":"leave","g":"` + eid(1) + `","extra":1}}`,
		`{"phone":{"v":1,"k":"word","g":"` + eid(1) + `","n":1,"prev":"` + eid(1) + `","w":"a","d":{}}}`,
		`{"phone":{"v":1,"k":"word","g":"` + eid(1) + `","n":1,"prev":"` + eid(1) + `","w":""}}`,
		`{"phone":{"v":1,"k":"word","g":"` + eid(1) + `","n":8,"prev":"` + eid(1) + `","w":"a"}}`,
		`{"phone":{"v":1,"k":"word","g":"nothex","n":1,"prev":"` + eid(1) + `","w":"a"}}`,
	}
	for _, meta := range void {
		if p, ok, err := ParsePhoneMetadata(meta); ok || err == nil || p != nil {
			t.Fatalf("%s must be void: ok=%v err=%v", meta, ok, err)
		}
	}
}

func TestAStartNeedsThreeToEightDistinctPlayersAndAShortWord(t *testing.T) {
	mk := func(players []string, w string) string {
		return metaOf(t, Phone{K: PhoneStart, Players: players, Word: w})
	}
	nine := []string{}
	for i := 1; i <= 9; i++ {
		nine = append(nine, node(byte(i)))
	}
	cases := map[string]string{
		"two players":   mk([]string{pA, pB}, "w"),
		"nine players":  mk(nine, "w"),
		"a duplicate":   mk([]string{pA, pB, pB}, "w"),
		"not an id":     mk([]string{pA, pB, "xyz"}, "w"),
		"empty word":    mk([]string{pA, pB, pC}, ""),
		"41 characters": mk([]string{pA, pB, pC}, strings.Repeat("я", 41)),
		"a newline":     mk([]string{pA, pB, pC}, "a\nb"),
	}
	for name, meta := range cases {
		if _, ok, err := ParsePhoneMetadata(meta); ok || err == nil {
			t.Fatalf("%s must not be a start", name)
		}
	}
	if _, ok, err := ParsePhoneMetadata(mk(nine[:8], strings.Repeat("я", 40))); !ok || err != nil {
		t.Fatalf("eight players and a word of 40 characters is a start: %v", err)
	}
	// the start of somebody who is not players[0] is not a game
	st := PhoneEntry{ID: eid(1), Author: pB, P: gameStart(t).P}
	if _, err := ResolvePhone(st, nil, 1, nil); err == nil {
		t.Fatal("a start from someone other than the first player was accepted")
	}
}

func TestTheChainGrowsByTurnsAndEndsWhenTheLastPlayerPlayed(t *testing.T) {
	s := gameStart(t)
	b := draw(t, 10, pB, 1, s.ID)
	c := word(t, 11, pC, 2, b.ID, "a goose in a hat")
	d := draw(t, 12, pD, 3, c.ID)
	st := resolve(t, b)
	if st.Over || st.Open == nil || st.Open.N != 2 || st.Open.Player != pC || st.Open.Kind != PhoneWord || st.Open.Prev != b.ID {
		t.Fatalf("after the first move turn 2 should be open for C to write a word: %+v", st.Open)
	}
	st = resolve(t, b, c, d)
	if !st.Over || st.Open != nil {
		t.Fatalf("the game should be over: %+v", st)
	}
	if got := chainWords(st); !reflect.DeepEqual(got, []string{"cat in boots", "<" + pB[:1] + ">", "a goose in a hat", "<" + pD[:1] + ">"}) {
		t.Fatalf("chain: %v", got)
	}
}

func TestAMoveOutOfTurnIsDropped(t *testing.T) {
	s := gameStart(t)
	good := resolve(t, draw(t, 10, pB, 1, s.ID))
	// C jumps in on turn 1; D plays turn 3 without turn 2; the starter plays again; a stranger plays
	stranger := node(9)
	noise := []PhoneEntry{
		draw(t, 11, pC, 1, s.ID),
		draw(t, 12, pD, 3, eid(10)),
		draw(t, 13, pA, 1, s.ID),
		draw(t, 14, stranger, 1, s.ID),
		word(t, 15, pC, 2, s.ID, "wrong prev"),
		word(t, 16, pC, 2, eid(10), "right"),
	}
	st := resolve(t, append([]PhoneEntry{draw(t, 10, pB, 1, s.ID)}, noise[:5]...)...)
	if !reflect.DeepEqual(st, good) {
		t.Fatalf("out-of-turn moves changed the game:\n got %+v\nwant %+v", st, good)
	}
	st = resolve(t, append([]PhoneEntry{draw(t, 10, pB, 1, s.ID)}, noise...)...)
	if len(st.Chain) != 3 || st.Chain[2].Word != "right" {
		t.Fatalf("the move in turn must count: %v", chainWords(st))
	}
}

func TestAWordCannotAnswerAWordNorADrawingADrawing(t *testing.T) {
	s := gameStart(t)
	st := resolve(t, word(t, 10, pB, 1, s.ID, "a word on a word"))
	if len(st.Chain) != 1 || st.Open == nil || st.Open.Kind != PhoneDraw {
		t.Fatalf("a word cannot follow the first word: %v", chainWords(st))
	}
	b := draw(t, 11, pB, 1, s.ID)
	st = resolve(t, b, draw(t, 12, pC, 2, b.ID))
	if len(st.Chain) != 2 || st.Open.Kind != PhoneWord {
		t.Fatalf("a drawing cannot follow a drawing: %v", chainWords(st))
	}
}

func TestARepeatedMoveCountsOnceAndTheSmallerIdWins(t *testing.T) {
	s := gameStart(t)
	first := draw(t, 20, pB, 1, s.ID)
	second := draw(t, 10, pB, 1, s.ID) // another message of B for the same turn
	one := resolve(t, first)
	st := resolve(t, first, first, second)
	if len(st.Chain) != 2 || st.Chain[1].ID != eid(10) {
		t.Fatalf("the smaller id should win: %+v", st.Chain)
	}
	if len(one.Chain) != 2 {
		t.Fatal("setup")
	}
	// the same message delivered twice is one message
	if !reflect.DeepEqual(resolve(t, first, first), one) {
		t.Fatal("a duplicate delivery changed the game")
	}
}

func TestTenTimesThePointsIsNotAMove(t *testing.T) {
	s := gameStart(t)
	big := &Doodle{V: DoodleVersion, Layer: 0}
	for i := 0; i < 10; i++ {
		big.Strokes = append(big.Strokes, DoodleStroke{T: 0, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(512))})
	}
	// 5120 points, ten times what a layer takes (2048) in a stroke list of ten
	meta := metaOf(t, Phone{K: PhoneDraw, G: eid(1), N: 1, Prev: s.ID, D: big})
	if p, ok, err := ParsePhoneMetadata(meta); ok || err == nil || p != nil {
		t.Fatalf("5120 points must be void: ok=%v err=%v", ok, err)
	}
	// ten times the strokes
	many := &Doodle{V: DoodleVersion, Layer: 0}
	for i := 0; i < 640; i++ {
		many.Strokes = append(many.Strokes, DoodleStroke{T: 0, W: 4, C: 1, P: EncodeDoodlePoints(doodlePoints(1))})
	}
	meta = metaOf(t, Phone{K: PhoneDraw, G: eid(1), N: 1, Prev: s.ID, D: many})
	if _, ok, err := ParsePhoneMetadata(meta); ok || err == nil {
		t.Fatal("640 strokes must be void")
	}
	// a layer made as a part of a chain, or by reference, is not a move either
	layered := drawing(t)
	layered.Layer, layered.Base = 1, eid(5)
	if _, ok, _ := ParsePhoneMetadata(metaOf(t, Phone{K: PhoneDraw, G: eid(1), N: 1, Prev: s.ID, D: layered})); ok {
		t.Fatal("a drawing that is a layer must not be a move")
	}
	ref := &Doodle{V: DoodleVersion, Layer: 0, Ref: &DoodleRef{ID: "x", Name: "d.fogd", Size: 5, Root: "ab"}}
	if _, ok, _ := ParsePhoneMetadata(metaOf(t, Phone{K: PhoneDraw, G: eid(1), N: 1, Prev: s.ID, D: ref})); ok {
		t.Fatal("a drawing by reference must not be a move")
	}
}

func TestTenTimesTheMessagesDoNotGrowTheGame(t *testing.T) {
	s := gameStart(t)
	good := resolve(t, draw(t, 5000, pB, 1, s.ID))
	var flood []PhoneEntry
	flood = append(flood, draw(t, 5000, pB, 1, s.ID))
	for i := 1; i <= 160; i++ { // ten times the number one author is read for
		flood = append(flood, draw(t, 10+i, pB, 1, s.ID))
		flood = append(flood, skip(t, 400+i, pC, 1, s.ID))
		flood = append(flood, draw(t, 800+i, pD, 1, s.ID))
	}
	st := resolve(t, flood...)
	if len(st.Chain) != 2 || len(st.Turns) != len(good.Turns) {
		t.Fatalf("the flood changed the shape of the game: chain %d turns %d", len(st.Chain), len(st.Turns))
	}
	// at most PhoneMaxPerAuthor entries of one author are read: only the smallest ids count
	if st.Chain[1].ID != eid(11) {
		t.Fatalf("the smallest ids of the first author should be read: %s", st.Chain[1].ID)
	}
}

func TestEveryOrderOfArrivalGivesTheSameGame(t *testing.T) {
	s := gameStart(t)
	b := draw(t, 10, pB, 1, s.ID)
	b2 := draw(t, 9, pB, 1, s.ID) // a repeat of B
	c := word(t, 11, pC, 2, b2.ID, "goose")
	cLate := word(t, 12, pC, 2, b.ID, "other goose") // built on the other copy
	dSkip := skip(t, 13, pA, 3, c.ID)                // A skips D after the time
	dMove := draw(t, 14, pD, 3, c.ID)
	lv := leave(t, 15, pB)
	stranger := draw(t, 16, node(9), 1, s.ID)
	all := []PhoneEntry{b, b2, c, cLate, dSkip, dMove, lv, stranger}
	late := func(string) (int64, bool) { return 0, true } // received long ago: the skip counts
	want, err := ResolvePhone(s, all, 1_000_000, late)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	var perm func(a []PhoneEntry, k int)
	perm = func(a []PhoneEntry, k int) {
		if k == len(a) {
			n++
			got, err := ResolvePhone(s, a, 1_000_000, late)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("order %d gave another game:\n got %+v\nwant %+v", n, got, want)
			}
			return
		}
		for i := k; i < len(a); i++ {
			a[k], a[i] = a[i], a[k]
			perm(a, k+1)
			a[k], a[i] = a[i], a[k]
		}
	}
	perm(append([]PhoneEntry(nil), all...), 0)
	if n != 40320 {
		t.Fatalf("permutations tried: %d", n)
	}
	if !want.Over || len(want.Chain) < 3 {
		t.Fatalf("the scenario should end: %+v", want)
	}
}

func TestAPlayerWhoLeavesIsPassedAndTheChainGoesOn(t *testing.T) {
	s := gameStart(t)
	b := draw(t, 10, pB, 1, s.ID)
	st := resolve(t, leave(t, 11, pC), b)
	if st.Open == nil || st.Open.N != 3 || st.Open.Player != pD || st.Open.Kind != PhoneWord || st.Open.Prev != b.ID {
		t.Fatalf("C left: D should write a word on B's drawing: %+v", st.Open)
	}
	if st.Turns[1].Status != "left" {
		t.Fatalf("turn of C: %+v", st.Turns)
	}
	d := word(t, 12, pD, 3, b.ID, "a word")
	st = resolve(t, leave(t, 11, pC), b, d)
	if !st.Over || chainWords(st)[2] != "a word" {
		t.Fatalf("the game should end with D's word: %+v", st)
	}
	// someone who is not in the game cannot make a player leave
	st = resolve(t, entryFrom(leave(t, 13, pB), node(9)), b)
	if len(st.Left) != 0 {
		t.Fatalf("a stranger's leave counted: %+v", st.Left)
	}
}

func entryFrom(e PhoneEntry, author string) PhoneEntry { e.Author = author; return e }

func TestTheTimeOfATurnIsTheReceiversNotTheSenders(t *testing.T) {
	s := gameStart(t)
	// a skip of B's turn by C: the drawing turn takes 120 s and 10 s of tolerance
	sk := skip(t, 10, pC, 1, s.ID)
	at := func(received, now int64) PhoneState {
		st, err := ResolvePhone(s, []PhoneEntry{sk}, now, func(string) (int64, bool) { return received, true })
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := at(0, 129_999); st.Open == nil || st.Open.N != 1 {
		t.Fatalf("a skip before the limit and the tolerance must be held: %+v", st.Turns)
	}
	if st := at(0, 130_000); st.Open == nil || st.Open.N != 2 || st.Turns[0].Status != "skip" {
		t.Fatalf("a skip after it must count: %+v", st.Turns)
	}
	// it counts later without being sent again
	if st := at(0, 5_000_000); st.Turns[0].Status != "skip" {
		t.Fatalf("a skip that was held must count: %+v", st.Turns)
	}
	// a word turn takes 45 s and 10 s
	b := draw(t, 11, pB, 1, s.ID)
	skW := skip(t, 12, pD, 2, b.ID)
	st, _ := ResolvePhone(s, []PhoneEntry{b, skW}, 60_000, func(id string) (int64, bool) { return 5_000, true })
	if st.Turns[1].Status != "skip" {
		t.Fatalf("55 s after the drawing the word turn is skipped: %+v", st.Turns)
	}
	st, _ = ResolvePhone(s, []PhoneEntry{b, skW}, 59_999, func(id string) (int64, bool) { return 5_000, true })
	if st.Turns[1].Status != "open" {
		t.Fatalf("a second earlier it is not: %+v", st.Turns)
	}
	// a pass by the player of the turn counts at once
	pass := skip(t, 13, pB, 1, s.ID)
	st, _ = ResolvePhone(s, []PhoneEntry{pass}, 1, func(string) (int64, bool) { return 0, true })
	if st.Turns[0].Status != "pass" {
		t.Fatalf("a pass must count at once: %+v", st.Turns)
	}
	// the clock of the sender is nowhere in the judge: a message that says it was sent long ago cannot
	// make a skip count. The messages have no time field at all.
	if reflect.TypeOf(Phone{}).NumField() > 9 {
		t.Fatal("a time field in a game message")
	}
}

func TestAMoveThatCameLateLosesToTheLongerChain(t *testing.T) {
	s := gameStart(t)
	sk := skip(t, 10, pA, 1, s.ID)    // A skips B's turn
	c := draw(t, 11, pC, 2, sk.ID)    // the skip took no item: the next move is a drawing again
	lateB := draw(t, 12, pB, 1, s.ID) // B's move, delayed
	old := func(string) (int64, bool) { return 0, true }
	st, _ := ResolvePhone(s, []PhoneEntry{sk, c, lateB}, 9_000_000, old)
	if st.Turns[0].Status != "skip" || st.Turns[1].Status != "done" {
		t.Fatalf("the chain with a skip and a move after it is longer: %+v", st.Turns)
	}
	// without anybody building on the skip, the late move beats the skip
	st, _ = ResolvePhone(s, []PhoneEntry{sk, lateB}, 9_000_000, old)
	if st.Turns[0].Status != "done" {
		t.Fatalf("a move beats a skip when the chains are equal: %+v", st.Turns)
	}
}

func TestAtMostThreeUnfinishedGamesAndOneOfEachStarter(t *testing.T) {
	mk := func(id int, author string) PhoneEntry {
		return PhoneEntry{ID: eid(id), Author: author, P: &Phone{K: PhoneStart, V: 1}}
	}
	notOver := func(PhoneEntry) bool { return false }
	got := AdmitPhoneGames([]PhoneEntry{mk(4, node(4)), mk(2, node(2)), mk(1, node(1)), mk(3, node(3)), mk(5, node(2))}, notOver)
	if !reflect.DeepEqual(got, []string{eid(1), eid(2), eid(3)}) {
		t.Fatalf("admitted: %v", got)
	}
	// a finished game frees the place, and the starter's own limit is for unfinished games only
	over := func(e PhoneEntry) bool { return e.ID == eid(1) }
	got = AdmitPhoneGames([]PhoneEntry{mk(1, node(1)), mk(2, node(1)), mk(3, node(2)), mk(4, node(3)), mk(5, node(4))}, over)
	if !reflect.DeepEqual(got, []string{eid(1), eid(2), eid(3), eid(4)}) {
		t.Fatalf("admitted after one finished: %v", got)
	}
}

// FuzzParsePhoneMetadata: whatever a modified client writes in a metadata string, reading it never panics, and what
// reads as a game message resolves (or is refused) without a panic and without growing past the limits.
func FuzzParsePhoneMetadata(f *testing.F) {
	st := `{"phone":{"v":1,"k":"start","players":["` + node(1) + `","` + node(2) + `","` + node(3) + `"],"word":"w"}}`
	f.Add(st)
	f.Add(`{"phone":{"v":1,"k":"word","g":"` + eid(1) + `","n":1,"prev":"` + eid(1) + `","w":"x"}}`)
	f.Add(`{"phone":{"v":1,"k":"leave","g":"` + eid(1) + `"}}`)
	f.Add(`{"phone":{"v":1,"k":"skip","g":"` + eid(1) + `","n":9,"prev":""}}`)
	f.Add(`{"phone":{"v":1,"k":"draw","g":"` + eid(1) + `","n":1,"prev":"` + eid(1) + `","d":{"v":1,"layer":0,"strokes":[{"t":0,"w":6,"c":2,"p":"ABAAgAICMAAA"}]}}}`)
	f.Add(`{"phone":{"v":1,"k":"start"},"doodle":{}}`)
	f.Fuzz(func(t *testing.T, meta string) {
		p, ok, err := ParsePhoneMetadata(meta)
		if ok && (p == nil || err != nil) {
			t.Fatalf("ok with %v %v", p, err)
		}
		if !ok {
			return
		}
		start := PhoneEntry{ID: eid(1), Author: node(1), P: &Phone{V: 1, K: PhoneStart, Players: []string{node(1), node(2), node(3)}, Word: "w"}}
		got, err := ResolvePhone(start, []PhoneEntry{{ID: eid(2), Author: node(2), P: p}}, 5, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Chain) > PhoneMaxPlayers || len(got.Turns) > PhoneMaxPlayers {
			t.Fatalf("a game grew: %+v", got)
		}
	})
}

// BenchmarkResolvePhone: the judge on a full game (8 players) with the most entries a receiver reads (64), as the screen
// asks for it on every change of the chat.
func BenchmarkResolvePhone(b *testing.B) {
	t := &testing.T{}
	players := []string{}
	for i := 1; i <= 8; i++ {
		players = append(players, node(byte(i)))
	}
	s := PhoneEntry{ID: eid(1), Author: players[0], P: &Phone{V: 1, K: PhoneStart, Players: players, Word: "w"}}
	var es []PhoneEntry
	prev, kind := s.ID, PhoneDraw
	for n := 1; n <= 7; n++ {
		id := eid(100 + n)
		p := &Phone{V: 1, K: kind, G: s.ID, N: n, Prev: prev}
		if kind == PhoneDraw {
			p.D = drawing(t)
		} else {
			p.W = "w"
		}
		es = append(es, PhoneEntry{ID: id, Author: players[n], P: p})
		prev = id
		if kind == PhoneDraw {
			kind = PhoneWord
		} else {
			kind = PhoneDraw
		}
	}
	for i := 0; len(es) < PhoneMaxEntries; i++ { // the rest: repeats and noise of the players
		es = append(es, PhoneEntry{ID: eid(1000 + i), Author: players[1+i%7], P: &Phone{V: 1, K: PhoneSkip, G: s.ID, N: 1 + i%7, Prev: s.ID}})
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ResolvePhone(s, es, 1, nil); err != nil {
			b.Fatal(err)
		}
	}
}
