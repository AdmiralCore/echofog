// Package wrapped counts the recap of a group for a month or a year from the conversation log
// (docs/protocol/v2/wrapped.md). It reads nothing but the messages it is given.
package wrapped

import (
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// Period is a calendar month or year in UTC: [From, To) in milliseconds.
type Period struct {
	Key      string
	From, To int64
}

// ParsePeriod reads "YYYY-MM" or "YYYY" (UTC, years 1970 to 2999).
func ParsePeriod(key string) (Period, bool) {
	var y, mo int
	switch len(key) {
	case 4:
		if _, ok := atoi(key, &y); !ok {
			return Period{}, false
		}
		if y < 1970 || y > 2999 {
			return Period{}, false
		}
		return Period{Key: key, From: utc(y, 1), To: utc(y+1, 1)}, true
	case 7:
		if key[4] != '-' {
			return Period{}, false
		}
		if _, ok := atoi(key[:4], &y); !ok {
			return Period{}, false
		}
		if _, ok := atoi(key[5:], &mo); !ok || mo < 1 || mo > 12 || y < 1970 || y > 2999 {
			return Period{}, false
		}
		ny, nm := y, mo+1
		if nm == 13 {
			ny, nm = y+1, 1
		}
		return Period{Key: key, From: utc(y, mo), To: utc(ny, nm)}, true
	}
	return Period{}, false
}

func atoi(s string, out *int) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	*out = n
	return n, true
}

func utc(y, m int) int64 { return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC).UnixMilli() }

// Options says who "I" am and whether I am left out of the recap.
type Options struct {
	Self string
	Hide bool
}

// Stat is an item won by somebody: its value, and whether the winner is this account.
type Stat struct {
	Value int  `json:"value"`
	Mine  bool `json:"mine,omitempty"`
}

// Meme is the message with the most reactions: how many, and the emoji most of them were.
type Meme struct {
	Reactions int    `json:"reactions"`
	Emoji     string `json:"emoji,omitempty"`
}

// Result is the recap of one group for one period. It names nobody.
type Result struct {
	Period   string `json:"period"`
	Messages int    `json:"messages"`
	Chatty   Stat   `json:"chatty"`
	Night    Stat   `json:"night"`
	Meme     Meme   `json:"meme"`
	Combo    Stat   `json:"combo"`
	Hidden   bool   `json:"hidden,omitempty"`
}

const (
	comboN        = 5      // docs/protocol/v2/combos.md §2
	comboWindowMs = 60_000 // the same
	maxEmojiBytes = 16
)

// Count computes the recap of the messages of one group in a period. The answer depends only on the
// messages: not on their order, the reading clock or anything else.
func Count(msgs []convlog.Message, p Period, o Options) Result {
	r := Result{Period: p.Key, Hidden: o.Hide}
	talk := map[string]int{}
	night := map[string]int{}
	type memeBest struct {
		n     int
		ts    int64
		id    string
		emoji string
	}
	var meme memeBest
	var combo struct {
		n    int
		end  int64
		mine bool
		ok   bool
	}
	for _, m := range msgs {
		if m.Deleted || m.Legacy || (m.Kind != "text" && m.Kind != "file") || m.TS < p.From || m.TS >= p.To {
			continue
		}
		if o.Hide && m.Author == o.Self {
			continue
		}
		r.Messages++
		talk[m.Author]++
		if time.UnixMilli(m.TS).UTC().Hour() < 4 {
			night[m.Author]++
		}
		total, topEmoji, topN := 0, "", 0
		for _, re := range m.Reactions {
			by := re.By
			if o.Hide {
				by = without(by, o.Self)
			}
			total += len(by)
			if len(by) > topN || (len(by) == topN && len(by) > 0 && re.Emoji < topEmoji) {
				topN, topEmoji = len(by), re.Emoji
			}
			if n, end, mine, ok := biggestBurst(re, o); ok &&
				(!combo.ok || n > combo.n || (n == combo.n && end < combo.end)) {
				combo.n, combo.end, combo.mine, combo.ok = n, end, mine, true
			}
		}
		if total > 0 && (total > meme.n || (total == meme.n && (m.TS < meme.ts || (m.TS == meme.ts && m.ID < meme.id)))) {
			meme = memeBest{n: total, ts: m.TS, id: m.ID, emoji: topEmoji}
		}
	}
	r.Chatty = winner(talk, o)
	r.Night = winner(night, o)
	r.Meme = Meme{Reactions: meme.n, Emoji: grapheme(meme.emoji)}
	if combo.ok {
		r.Combo = Stat{Value: combo.n, Mine: combo.mine && !o.Hide}
	}
	return r
}

// winner is the author with the highest count; a tie goes to the lowest id, so every device agrees.
func winner(counts map[string]int, o Options) Stat {
	best, who := 0, ""
	for a, n := range counts {
		if n > best || (n == best && a < who) {
			best, who = n, a
		}
	}
	return Stat{Value: best, Mine: best > 0 && !o.Hide && who == o.Self}
}

func without(by []string, self string) []string {
	out := make([]string, 0, len(by))
	for _, b := range by {
		if b != self {
			out = append(out, b)
		}
	}
	return out
}

// biggestBurst is the largest set of distinct people who reacted with one emoji inside 60 s of the
// first of them, when it has at least five and every reaction carries a signed time. end is the time
// of its last reaction and mine whether this account is one of them.
func biggestBurst(re convlog.Reaction, o Options) (n int, end int64, mine, ok bool) {
	if len(re.By) < comboN || len(re.At) < len(re.By) {
		return 0, 0, false, false
	}
	type h struct {
		who string
		at  int64
	}
	seen := map[string]bool{}
	var hs []h
	for i, who := range re.By {
		if re.At[i] <= 0 {
			return 0, 0, false, false // no signed time: the log cannot burst this
		}
		if (o.Hide && who == o.Self) || seen[who] {
			continue
		}
		seen[who] = true
		hs = append(hs, h{who, re.At[i]})
	}
	sort.Slice(hs, func(i, j int) bool {
		if hs[i].at != hs[j].at {
			return hs[i].at < hs[j].at
		}
		return hs[i].who < hs[j].who
	})
	for i := range hs {
		j := i
		for j+1 < len(hs) && hs[j+1].at-hs[i].at <= comboWindowMs {
			j++
		}
		size := j - i + 1
		if size < comboN {
			continue
		}
		if !ok || size > n || (size == n && hs[j].at < end) {
			n, end, ok, mine = size, hs[j].at, true, false
			for k := i; k <= j; k++ {
				if hs[k].who == o.Self {
					mine = true
				}
			}
		}
	}
	return n, end, mine, ok
}

// grapheme keeps an emoji of at most 16 bytes; anything longer is not an emoji of a reaction and is dropped.
func grapheme(e string) string {
	if len(e) > maxEmojiBytes {
		return ""
	}
	return e
}
