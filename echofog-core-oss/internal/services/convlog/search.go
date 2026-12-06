package convlog

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode"
)

// Search by text over the local log (CHAT-SEARCH-1). The log is already on this device in the clear, so there is no
// second copy of the text: no index file, nothing written, and the query is never stored. A search walks the chat's
// order index, newest first, and looks at the rendered message: an edited message is its last text, a deleted one
// shows none. Whole words and the beginnings of words match; case and "ё"/"е" do not matter.

// maxTerms bounds a query: more words than this are not looked at.
const maxTerms = 8

// searchChunk is how many messages are read from the store at a time.
const searchChunk = 256

// searchBudget is how many messages one call looks at at most: reading a message costs about ten microseconds (the
// store opens each one), so a call stays within 100-150 ms however long the chat is. A call that used its budget
// without enough hits returns the cursor of the rest, and the caller asks again.
const searchBudget = 10000

// fold lowers one rune; "ё" is "е". One rune in, one rune out, so the indexes of a folded text are those of the text.
func fold(r rune) rune {
	if r == 'ё' || r == 'Ё' {
		return 'е'
	}
	return unicode.ToLower(r)
}

// Fold lowers the case of s and treats "ё" as "е", one rune for one rune.
func Fold(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		out = append(out, fold(r))
	}
	return string(out)
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// SearchTerms splits a query into the folded words that all must be found.
func SearchTerms(q string) []string {
	var out []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 && len(out) < maxTerms {
			out = append(out, string(cur))
		}
		cur = cur[:0]
	}
	for _, r := range q {
		if isWordRune(r) {
			cur = append(cur, fold(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

// wordsOf returns the rune ranges of the words of text.
func wordsOf(text []rune) [][2]int {
	var out [][2]int
	start := -1
	for i, r := range text {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			out = append(out, [2]int{start, i})
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(text)})
	}
	return out
}

// MatchText reports whether every term begins some word of text, and the rune ranges of those words.
func MatchText(text string, terms []string) ([][2]int, bool) {
	if len(terms) == 0 || text == "" {
		return nil, false
	}
	rs := []rune(text)
	folded := make([]rune, len(rs))
	for i, r := range rs {
		folded[i] = fold(r)
	}
	words := wordsOf(folded)
	var marks [][2]int
	for _, term := range terms {
		tr := []rune(term)
		hit := false
		for _, w := range words {
			if w[1]-w[0] >= len(tr) && string(folded[w[0]:w[0]+len(tr)]) == term {
				marks = append(marks, w)
				hit = true
				break
			}
		}
		if !hit {
			return nil, false
		}
	}
	return dedupeMarks(marks), true
}

// dedupeMarks sorts the ranges by place and drops the repeats (two terms may name one word).
func dedupeMarks(in [][2]int) [][2]int {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && in[j][0] < in[j-1][0]; j-- {
			in[j], in[j-1] = in[j-1], in[j]
		}
	}
	out := in[:0]
	for _, m := range in {
		if len(out) > 0 && out[len(out)-1] == m {
			continue
		}
		out = append(out, m)
	}
	return out
}

// Snippet cuts about width runes of text round the first mark; the marks are shifted to it. A cut end is shown by "…".
func Snippet(text string, marks [][2]int, width int) (string, [][2]int) {
	rs := []rune(text)
	if width <= 0 || len(rs) <= width {
		return text, marks
	}
	first := 0
	if len(marks) > 0 {
		first = marks[0][0]
	}
	start := first - width/4
	if start < 0 {
		start = 0
	}
	end := start + width
	if end > len(rs) {
		end = len(rs)
		if start = end - width; start < 0 {
			start = 0
		}
	}
	var out []rune
	shift := -start
	if start > 0 {
		out = append(out, '…')
		shift++
	}
	out = append(out, rs[start:end]...)
	if end < len(rs) {
		out = append(out, '…')
	}
	var kept [][2]int
	for _, m := range marks {
		if m[0] >= start && m[1] <= end {
			kept = append(kept, [2]int{m[0] + shift, m[1] + shift})
		}
	}
	return string(out), kept
}

// mayMatch is the cheap test before a message is decoded: the stored view holds every term, folded, as a piece of text.
// It only says "no" for sure; the real match is MatchText. (A message is JSON, in which letters stay as they are.)
func mayMatch(raw []byte, terms []string) bool {
	low := bytes.ReplaceAll(bytes.ToLower(raw), []byte("ё"), []byte("е"))
	for _, t := range terms {
		if !bytes.Contains(low, []byte(t)) {
			return false
		}
	}
	return true
}

// renderIfMayMatch is render for a search: a message that cannot hold the terms is not decoded.
func (l *Log) renderIfMayMatch(bc, conv, id string, terms []string) (Message, bool) {
	raw, err := l.st.Get(viewKey(bc, id))
	if err != nil || !mayMatch(raw, terms) {
		return Message{}, false
	}
	var v View
	if json.Unmarshal(raw, &v) != nil || !v.Present {
		return Message{}, false
	}
	v.ID = id
	return v.Render(conv, l.selfHex), true
}

// searchable is a message a search may show: written text of a person, not removed, not a line the app wrote.
func searchable(m Message) bool {
	return !m.Deleted && !m.Withheld && !m.Silent && m.Kind != "system"
}

// matches reports whether the message holds the terms in its text or the name of its file.
func matches(m Message, terms []string) bool {
	if _, ok := MatchText(m.Text, terms); ok {
		return true
	}
	if m.File != nil {
		_, ok := MatchText(m.File.Name, terms)
		return ok
	}
	return false
}

// SearchHit is a message that matched and the cursor that resumes right after it ("" when it was the last one).
type SearchHit struct {
	Message Message
	After   string
}

// SearchIn walks the messages of one chat or channel ("" the main one), newest first, from cursor ("" the newest), and
// returns up to limit of them that hold every term, with the cursor of the rest ("" when the end was reached). The
// messages of threads are not in the order index and are not searched here.
func (l *Log) SearchIn(c Conv, channel string, terms []string, cursor string, limit int) ([]SearchHit, string, error) {
	if len(terms) == 0 {
		return nil, "", nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	l.views.RLock()
	defer l.views.RUnlock()
	bc := l.bc(c.ID)
	conv := c.ID.String()
	prefix := orderPrefix(bc)
	if channel != "" {
		prefix = chanOrderPrefix(bc, channel)
	}
	start := prefix
	if cursor != "" {
		b, err := hex.DecodeString(cursor)
		if err != nil || !bytes.HasPrefix(b, prefix) {
			return nil, "", errors.New("bad cursor")
		}
		start = b
	}
	var out []SearchHit
	scanned := 0
	for {
		entries, err := l.st.FindValuesSeek(prefix, start, searchChunk+1)
		if err != nil {
			return nil, "", err
		}
		scan := entries
		more := len(entries) > searchChunk
		if more {
			scan = entries[:searchChunk]
		}
		for i, e := range scan {
			scanned++
			if scanned > searchBudget && i+1 < len(entries) {
				return out, hex.EncodeToString(e.Key), nil // the budget is spent: the rest is for the next call
			}
			m, ok := l.renderIfMayMatch(bc, conv, string(e.Value), terms)
			if !ok || !searchable(m) || !matches(m, terms) {
				continue
			}
			after := ""
			if i+1 < len(entries) {
				after = hex.EncodeToString(entries[i+1].Key)
			}
			out = append(out, SearchHit{Message: m, After: after})
			if len(out) == limit {
				return out, after, nil
			}
		}
		if !more {
			return out, "", nil
		}
		start = entries[searchChunk].Key
	}
}
