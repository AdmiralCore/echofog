package convlog

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFoldAndTerms(t *testing.T) {
	if Fold("Ёлка ПРИВЕТ Hello") != "елка привет hello" {
		t.Fatalf("fold: %q", Fold("Ёлка ПРИВЕТ Hello"))
	}
	if len([]rune(Fold("Ёё"))) != 2 {
		t.Fatal("fold must keep one rune for one rune")
	}
	if got := SearchTerms("  Ёж   ПРИВ  "); !reflect.DeepEqual(got, []string{"еж", "прив"}) {
		t.Fatalf("terms: %v", got)
	}
	if SearchTerms("   ") != nil && len(SearchTerms("   ")) != 0 {
		t.Fatal("a blank query has no terms")
	}
}

func TestMatchText(t *testing.T) {
	cases := []struct {
		text, q string
		ok      bool
		marks   [][2]int
	}{
		{"Привет, мир", "прив", true, [][2]int{{0, 6}}},
		{"Привет, мир", "ПРИВЕТ", true, [][2]int{{0, 6}}},
		{"Привет, мир", "ривет", false, nil},
		{"Привет, мир", "мир прив", true, [][2]int{{0, 6}, {8, 11}}},
		{"Привет, мир", "мир пока", false, nil},
		{"Ёлка стоит", "елка", true, [][2]int{{0, 4}}},
		{"елка стоит", "ЁЛКА", true, [][2]int{{0, 4}}},
		{"Hello World", "wor", true, [][2]int{{6, 11}}},
		{"", "a", false, nil},
	}
	for _, c := range cases {
		marks, ok := MatchText(c.text, SearchTerms(c.q))
		if ok != c.ok || (ok && !reflect.DeepEqual(marks, c.marks)) {
			t.Errorf("%q in %q: %v %v, want %v %v", c.q, c.text, ok, marks, c.ok, c.marks)
		}
	}
}

func TestSnippet(t *testing.T) {
	long := strings.Repeat("слово ", 40) + "искомое " + strings.Repeat("конец ", 40)
	marks, ok := MatchText(long, SearchTerms("искомое"))
	if !ok {
		t.Fatal("no match")
	}
	s, m := Snippet(long, marks, 60)
	if n := len([]rune(s)); n > 70 {
		t.Fatalf("snippet is %d runes", n)
	}
	if len(m) != 1 || string([]rune(s)[m[0][0]:m[0][1]]) != "искомое" {
		t.Fatalf("mark %v in %q", m, s)
	}
	if !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") {
		t.Fatalf("a cut snippet says so: %q", s)
	}
	short, sm := Snippet("Привет мир", [][2]int{{0, 6}}, 60)
	if short != "Привет мир" || !reflect.DeepEqual(sm, [][2]int{{0, 6}}) {
		t.Fatalf("a short text stays whole: %q %v", short, sm)
	}
}

func searchTexts(t *testing.T, l *Log, c Conv, channel, q string) []string {
	t.Helper()
	var out []string
	cursor := ""
	for i := 0; i < 50; i++ {
		ms, next, err := l.SearchIn(c, channel, SearchTerms(q), cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range ms {
			out = append(out, m.Message.Text)
		}
		if next == "" {
			return out
		}
		cursor = next
	}
	t.Fatal("search does not end")
	return nil
}

func TestSearchInAGroup(t *testing.T) {
	f := newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("space")
	l := groupReplica(t, f, rules)
	ingest(t, l, c, member(t, l, c, roster(f, "owner")))
	say(t, l, c, "Привет, мир")
	say(t, l, c, "Ёлка во дворе")
	say(t, l, c, "hello World")
	_, gone := say(t, l, c, "секретное слово")
	_, kept := say(t, l, c, "старый текст")
	say(t, l, c, "ещё привет")

	if got := searchTexts(t, l, c, "", "привет"); !reflect.DeepEqual(got, []string{"ещё привет", "Привет, мир"}) {
		t.Fatalf("привет: %v", got)
	}
	if got := searchTexts(t, l, c, "", "ЕЛКА"); !reflect.DeepEqual(got, []string{"Ёлка во дворе"}) {
		t.Fatalf("ё/е: %v", got)
	}
	if got := searchTexts(t, l, c, "", "world"); len(got) != 1 {
		t.Fatalf("en: %v", got)
	}
	if got := searchTexts(t, l, c, "", "xyz"); len(got) != 0 {
		t.Fatalf("nothing: %v", got)
	}

	// a deleted message is not found; an edited one is found by its last text only
	if _, _, err := l.AppendDelete(c, gone); err != nil {
		t.Fatal(err)
	}
	if _, _, err := l.AppendEdit(c, kept, "новый текст"); err != nil {
		t.Fatal(err)
	}
	if got := searchTexts(t, l, c, "", "секретное"); len(got) != 0 {
		t.Fatalf("deleted found: %v", got)
	}
	if got := searchTexts(t, l, c, "", "старый"); len(got) != 0 {
		t.Fatalf("old text of an edit found: %v", got)
	}
	if got := searchTexts(t, l, c, "", "новый"); !reflect.DeepEqual(got, []string{"новый текст"}) {
		t.Fatalf("edited: %v", got)
	}
}

// A search needs no index: one call looks at no more than searchBudget messages and ends in a fraction of a second on a
// big log; a term found nowhere is looked for by several calls, each handing on the cursor.
func TestSearchSpeed(t *testing.T) {
	n := 12000 // 50 000 with SEARCH_FULL=1: building such a log takes about a minute and a half
	if os.Getenv("SEARCH_FULL") != "" {
		n = 50000
	}
	f := newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("space")
	l := groupReplica(t, f, rules)
	ingest(t, l, c, member(t, l, c, roster(f, "owner")))
	for i := 0; i < n; i++ {
		say(t, l, c, "сообщение номер "+strings.Repeat("слово ", 6)+"конец")
	}
	cursor, calls := "", 0
	var slowest time.Duration
	for {
		t0 := time.Now()
		ms, next, err := l.SearchIn(c, "", SearchTerms("нетакого"), cursor, 50)
		if d := time.Since(t0); d > slowest {
			slowest = d
		}
		if err != nil || len(ms) != 0 {
			t.Fatalf("%v %d", err, len(ms))
		}
		calls++
		if next == "" {
			break
		}
		cursor = next
		if calls > n/searchBudget+3 {
			t.Fatalf("too many calls: %d", calls)
		}
	}
	t.Logf("%d messages: %d calls, the slowest %v", n, calls, slowest)
	if want := (n + searchBudget - 1) / searchBudget; calls < want {
		t.Fatalf("the budget is not kept: %d calls for %d messages", calls, n)
	}
	if slowest > 300*time.Millisecond {
		t.Fatalf("one call took %v", slowest)
	}
}
