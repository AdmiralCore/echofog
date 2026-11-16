// Package wrapped counts the recap of a group for a month or a year from the conversation log
// (docs/protocol/v2/wrapped.md). It reads nothing but the messages it is given.
package wrapped

import "github.com/echofog/echofog-core/internal/services/convlog"

// Period is a calendar month or year in UTC: [From, To) in milliseconds.
type Period struct {
	Key      string
	From, To int64
}

// ParsePeriod reads "YYYY-MM" or "YYYY".
func ParsePeriod(key string) (Period, bool) { return Period{}, false }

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

// Count computes the recap of the messages of one group in a period.
func Count(msgs []convlog.Message, p Period, o Options) Result { return Result{} }
