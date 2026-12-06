package convlog

// Search by text over the local log (CHAT-SEARCH-1). Stubs; see search_test.go.

// Fold lowers the case of s and treats "ё" as "е", one rune for one rune.
func Fold(s string) string { return s }

// SearchTerms splits a query into the folded words that all must be found.
func SearchTerms(q string) []string { return nil }

// MatchText reports whether every term begins some word of text, and the rune ranges of those words.
func MatchText(text string, terms []string) ([][2]int, bool) { return nil, false }

// Snippet cuts about width runes of text round the first mark; the marks are shifted to it.
func Snippet(text string, marks [][2]int, width int) (string, [][2]int) { return "", nil }

// SearchIn walks the messages of one chat or channel, newest first, from cursor, and returns up to limit that match.
func (l *Log) SearchIn(c Conv, channel string, terms []string, cursor string, limit int) ([]Message, string, error) {
	return nil, "", nil
}
