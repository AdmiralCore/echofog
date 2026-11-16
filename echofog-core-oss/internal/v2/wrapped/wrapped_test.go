package wrapped

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

const (
	alice = "aa00000000000000000000000000000000000000000000000000000000000000"
	bob   = "bb00000000000000000000000000000000000000000000000000000000000000"
	carol = "cc00000000000000000000000000000000000000000000000000000000000000"
)

func ms(y int, mo time.Month, d, h, mi, s int) int64 {
	return time.Date(y, mo, d, h, mi, s, 0, time.UTC).UnixMilli()
}

var seq int

func msg(author string, ts int64) convlog.Message {
	seq++
	return convlog.Message{ID: "msgid" + string(rune('a'+seq%26)) + string(rune('a'+seq/26%26)), Author: author, TS: ts, Kind: "text"}
}

func marchPeriod(t *testing.T) Period {
	t.Helper()
	p, ok := ParsePeriod("2026-03")
	if !ok {
		t.Fatal("2026-03 must parse")
	}
	return p
}

func TestParsePeriod(t *testing.T) {
	m, ok := ParsePeriod("2026-03")
	if !ok || m.From != ms(2026, 3, 1, 0, 0, 0) || m.To != ms(2026, 4, 1, 0, 0, 0) || m.Key != "2026-03" {
		t.Fatalf("a month is [1 March, 1 April) UTC: %+v %v", m, ok)
	}
	y, ok := ParsePeriod("2026")
	if !ok || y.From != ms(2026, 1, 1, 0, 0, 0) || y.To != ms(2027, 1, 1, 0, 0, 0) {
		t.Fatalf("a year: %+v %v", y, ok)
	}
	dec, _ := ParsePeriod("2026-12")
	if dec.To != ms(2027, 1, 1, 0, 0, 0) {
		t.Fatalf("December ends at the new year: %d", dec.To)
	}
	for _, bad := range []string{"", "2026-13", "2026-00", "26-03", "2026-3", "abcd", "2026-03-01", "1969", "3000"} {
		if _, ok := ParsePeriod(bad); ok {
			t.Fatalf("%q must not parse", bad)
		}
	}
}

func history() []convlog.Message {
	var h []convlog.Message
	for i := 0; i < 5; i++ { // bob writes five
		h = append(h, msg(bob, ms(2026, 3, 2+i, 12, 0, 0)))
	}
	for i := 0; i < 3; i++ {
		h = append(h, msg(alice, ms(2026, 3, 10+i, 13, 0, 0)))
	}
	h = append(h, msg(carol, ms(2026, 3, 20, 14, 0, 0)))
	for i := 0; i < 4; i++ { // the night: carol four times between 00:00 and 03:59 UTC
		h = append(h, msg(carol, ms(2026, 3, 21+i, 1, 30, 0)))
	}
	h = append(h, msg(alice, ms(2026, 3, 25, 3, 59, 59)))
	h = append(h, msg(alice, ms(2026, 3, 26, 4, 0, 0))) // 04:00 is not night
	return h
}

func TestChattyAndNightAreCountedFromSignedTimes(t *testing.T) {
	r := Count(history(), marchPeriod(t), Options{Self: alice})
	// bob 5, alice 3+1+1 = 5, carol 1+4 = 5: all tie, the lowest id (alice) wins
	if r.Chatty.Value != 5 || !r.Chatty.Mine {
		t.Fatalf("a tie goes to the lowest id (alice): %+v", r.Chatty)
	}
	if r.Night.Value != 4 || r.Night.Mine {
		t.Fatalf("carol wrote four times at night, alice once: %+v", r.Night)
	}
	if r.Messages != 15 {
		t.Fatalf("messages counted: %d", r.Messages)
	}
}

func TestWhatIsNotAMessageIsNotCounted(t *testing.T) {
	h := history()
	del := msg(carol, ms(2026, 3, 5, 1, 0, 0))
	del.Deleted = true
	leg := msg(carol, ms(2026, 3, 5, 1, 5, 0))
	leg.Legacy = true
	sys := msg(carol, ms(2026, 3, 5, 1, 6, 0))
	sys.Kind = "system"
	call := msg(carol, ms(2026, 3, 5, 1, 7, 0))
	call.Kind = "call"
	before := msg(carol, ms(2026, 2, 28, 23, 59, 59))
	after := msg(carol, ms(2026, 4, 1, 0, 0, 0)) // the end of the month is exclusive
	file := msg(carol, ms(2026, 3, 5, 1, 8, 0))
	file.Kind = "file" // a file counts
	r0 := Count(h, marchPeriod(t), Options{Self: alice})
	r := Count(append(h, del, leg, sys, call, before, after, file), marchPeriod(t), Options{Self: alice})
	if r.Messages != r0.Messages+1 || r.Night.Value != r0.Night.Value+1 {
		t.Fatalf("only the file counts: before %+v after %+v", r0, r)
	}
}

func TestMemeIsTheMessageWithMostReactionsAndItsTopEmoji(t *testing.T) {
	h := history()
	a := msg(bob, ms(2026, 3, 3, 12, 0, 0))
	a.Reactions = []convlog.Reaction{{Emoji: "😂", By: []string{alice, carol}, At: []int64{1, 2}}, {Emoji: "👍", By: []string{bob}, At: []int64{3}}}
	b := msg(carol, ms(2026, 3, 4, 12, 0, 0))
	b.Reactions = []convlog.Reaction{{Emoji: "🔥", By: []string{alice, bob, carol, "dd", "ee"}, At: []int64{1, 2, 3, 4, 5}}}
	d := msg(alice, ms(2026, 4, 2, 12, 0, 0)) // April: not for March
	d.Reactions = []convlog.Reaction{{Emoji: "💀", By: make([]string, 9), At: make([]int64, 9)}}
	r := Count(append(append([]convlog.Message{}, h...), a, b, d), marchPeriod(t), Options{Self: alice})
	if r.Meme.Reactions != 5 || r.Meme.Emoji != "🔥" {
		t.Fatalf("the meme of March: %+v", r.Meme)
	}
	b.Deleted = true // a deleted message cannot be the meme
	r = Count(append(append([]convlog.Message{}, h...), a, b), marchPeriod(t), Options{Self: alice})
	if r.Meme.Reactions != 3 || r.Meme.Emoji != "😂" {
		t.Fatalf("without the deleted one: %+v", r.Meme)
	}
}

func burst(emoji string, who []string, at []int64) convlog.Message {
	m := msg(bob, ms(2026, 3, 6, 12, 0, 0))
	m.Reactions = []convlog.Reaction{{Emoji: emoji, By: who, At: at}}
	return m
}

func TestComboIsFiveOrMorePeopleInSixtySeconds(t *testing.T) {
	t0 := ms(2026, 3, 6, 12, 0, 0)
	five := burst("🎉", []string{alice, bob, carol, "dd", "ee"}, []int64{t0, t0 + 10_000, t0 + 20_000, t0 + 30_000, t0 + 60_000})
	r := Count([]convlog.Message{five}, marchPeriod(t), Options{Self: alice})
	if r.Combo.Value != 5 || !r.Combo.Mine {
		t.Fatalf("five people in exactly 60 s, and alice is one: %+v", r.Combo)
	}
	slow := burst("🎉", []string{alice, bob, carol, "dd", "ee"}, []int64{t0, t0 + 10_000, t0 + 20_000, t0 + 30_000, t0 + 60_001})
	if r := Count([]convlog.Message{slow}, marchPeriod(t), Options{Self: alice}); r.Combo.Value != 0 {
		t.Fatalf("61 s is not a burst: %+v", r.Combo)
	}
	four := burst("🎉", []string{alice, bob, carol, "dd"}, []int64{t0, t0 + 1, t0 + 2, t0 + 3})
	if r := Count([]convlog.Message{four}, marchPeriod(t), Options{Self: alice}); r.Combo.Value != 0 {
		t.Fatalf("four people are not a combo: %+v", r.Combo)
	}
	seven := burst("🎉", []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7"}, []int64{t0, t0 + 1, t0 + 2, t0 + 3, t0 + 4, t0 + 5, t0 + 6})
	r = Count([]convlog.Message{five, seven}, marchPeriod(t), Options{Self: alice})
	if r.Combo.Value != 7 || r.Combo.Mine {
		t.Fatalf("the record is seven, and alice is not in it: %+v", r.Combo)
	}
	unsigned := burst("🎉", []string{alice, bob, carol, "dd", "ee"}, []int64{0, 0, 0, 0, 0})
	if r := Count([]convlog.Message{unsigned}, marchPeriod(t), Options{Self: alice}); r.Combo.Value != 0 {
		t.Fatalf("reactions with no signed time prove no burst: %+v", r.Combo)
	}
}

func TestHidingMeLeavesMyEventsOutAndMarksNothingAsMine(t *testing.T) {
	r := Count(history(), marchPeriod(t), Options{Self: alice, Hide: true})
	// without alice: bob 5, carol 5; the lower id is bob
	if r.Chatty.Value != 5 || r.Chatty.Mine {
		t.Fatalf("alice is out: bob wins, nothing is mine: %+v", r.Chatty)
	}
	if r.Messages != 15-5 {
		t.Fatalf("my messages are not counted: %d", r.Messages)
	}
	if !r.Hidden {
		t.Fatal("the result says it was computed with the switch on")
	}
	t0 := ms(2026, 3, 6, 12, 0, 0)
	five := burst("🎉", []string{alice, bob, carol, "dd", "ee"}, []int64{t0, t0 + 1, t0 + 2, t0 + 3, t0 + 4})
	if r := Count([]convlog.Message{five}, marchPeriod(t), Options{Self: alice, Hide: true}); r.Combo.Value != 0 {
		t.Fatalf("a burst I was part of loses me and drops to four: %+v", r.Combo)
	}
	m := msg(bob, ms(2026, 3, 3, 12, 0, 0))
	m.Reactions = []convlog.Reaction{{Emoji: "😂", By: []string{alice, carol}, At: []int64{1, 2}}}
	if r := Count([]convlog.Message{m}, marchPeriod(t), Options{Self: alice, Hide: true}); r.Meme.Reactions != 1 {
		t.Fatalf("alice's reaction is left out: %+v", r.Meme)
	}
}

func TestTheResultNamesNobody(t *testing.T) {
	r := Count(history(), marchPeriod(t), Options{Self: alice})
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{alice, bob, carol, "aa00", "bb00", "cc00", "msgid"} {
		if strings.Contains(string(raw), id) {
			t.Fatalf("the result carries %q: %s", id, raw)
		}
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"period": true, "messages": true, "chatty": true, "night": true, "meme": true, "combo": true, "hidden": true}
	for k := range keys {
		if !allowed[k] {
			t.Fatalf("a field outside the whitelist: %s", k)
		}
	}
}

func TestTheOrderOfTheLogDoesNotChangeTheRecap(t *testing.T) {
	h := history()
	want := Count(h, marchPeriod(t), Options{Self: carol})
	if want.Messages == 0 {
		t.Fatal("setup")
	}
	for i := 0; i < 20; i++ {
		rand.Shuffle(len(h), func(a, b int) { h[a], h[b] = h[b], h[a] })
		if got := Count(h, marchPeriod(t), Options{Self: carol}); got != want {
			t.Fatalf("shuffle %d: %+v, want %+v", i, got, want)
		}
	}
}

func TestAnEmptyGroupHasAnEmptyRecap(t *testing.T) {
	r := Count(nil, marchPeriod(t), Options{Self: alice})
	if r.Period != "2026-03" || r.Messages != 0 || r.Chatty.Value != 0 || r.Night.Value != 0 || r.Meme.Reactions != 0 || r.Combo.Value != 0 || r.Chatty.Mine {
		t.Fatalf("%+v", r)
	}
}

func TestEmojiIsOneShortGrapheme(t *testing.T) {
	m := msg(bob, ms(2026, 3, 3, 12, 0, 0))
	m.Reactions = []convlog.Reaction{{Emoji: strings.Repeat("x", 40), By: []string{alice}, At: []int64{1}}}
	if r := Count([]convlog.Message{m}, marchPeriod(t), Options{Self: alice}); len(r.Meme.Emoji) > 16 {
		t.Fatalf("an emoji of %d bytes reached the result", len(r.Meme.Emoji))
	}
}

func TestTheNightEndsAtFourUTCToTheMillisecond(t *testing.T) {
	in := msg(bob, ms(2026, 3, 9, 3, 59, 59)+999)
	out := msg(bob, ms(2026, 3, 10, 4, 0, 0))
	start := msg(carol, ms(2026, 3, 11, 0, 0, 0))
	if r := Count([]convlog.Message{out}, marchPeriod(t), Options{Self: alice}); r.Night.Value != 0 {
		t.Fatalf("04:00:00.000 is day: %+v", r.Night)
	}
	if r := Count([]convlog.Message{in}, marchPeriod(t), Options{Self: alice}); r.Night.Value != 1 {
		t.Fatalf("03:59:59.999 is night: %+v", r.Night)
	}
	if r := Count([]convlog.Message{start}, marchPeriod(t), Options{Self: alice}); r.Night.Value != 1 {
		t.Fatalf("00:00:00.000 is night: %+v", r.Night)
	}
}

func FuzzParsePeriod(f *testing.F) {
	for _, s := range []string{"2026-03", "2026", "", "2026-13", "9999", "2026-3-1"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p, ok := ParsePeriod(s)
		if !ok {
			return
		}
		if p.To <= p.From || p.Key != s {
			t.Fatalf("an accepted period %q is %+v", s, p)
		}
	})
}
