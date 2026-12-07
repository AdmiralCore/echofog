package convlog

import (
	"encoding/hex"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
)

// Polls (docs/protocol/v2/polls.md). A poll is a message that carries a PollDef; a vote is an event of kind
// KindPollVote aimed at it and the author's KindPollClose ends it. Nothing is counted when an event is applied:
// the view keeps each member's latest vote and the close, and Render tallies them, so every node that holds the
// same events shows the same totals whatever order they arrived in.
const (
	// KindPollVote is a member's vote on a poll (target = the poll message; body = PollVoteBody).
	KindPollVote uint32 = 19
	// KindPollClose closes a poll (target = the poll message; no body). Only the poll's author's counts.
	KindPollClose uint32 = 20

	MaxPollQuestion = 300 // runes
	MaxPollOption   = 100 // runes
	MinPollOptions  = 2
	MaxPollOptions  = 10
)

// ErrBadPoll is a poll that breaks the limits.
var ErrBadPoll = errors.New("convlog: bad poll")

// PollSpec is what a new poll asks.
type PollSpec struct {
	Question string
	Options  []string
	Multi    bool
	ClosesAt int64 // unix ms, 0 = never
}

func validPollText(s string, max int) bool {
	s = strings.TrimSpace(s)
	return s != "" && utf8.RuneCountInString(s) <= max && validText(s)
}

func validPoll(p *PollDef) bool {
	if p == nil || !validPollText(p.Question, MaxPollQuestion) || len(p.Options) < MinPollOptions || len(p.Options) > MaxPollOptions || p.ClosesAt < 0 {
		return false
	}
	seen := map[string]bool{}
	for _, o := range p.Options {
		if !validPollText(o, MaxPollOption) || seen[o] {
			return false
		}
		seen[o] = true
	}
	return true
}

// AppendPoll posts a poll in the conversation (or one of a group's channels).
func (l *Log) AppendPoll(c Conv, channel string, s PollSpec, replyTo, thread EventID) ([]byte, EventID, error) {
	if channel != "" && (c.Kind != KindGroup || !validChannelID(channel)) {
		return nil, EventID{}, ErrBadPoll
	}
	def := &PollDef{Question: s.Question, Options: s.Options, Multi: s.Multi, ClosesAt: s.ClosesAt}
	if !validPoll(def) {
		return nil, EventID{}, ErrBadPoll
	}
	return l.Append(c, Draft{Kind: KindMsg, ReplyTo: replyTo, Thread: thread, Ext: extFor(channel),
		Body: encodeBody(&MsgBody{Text: s.Question, Poll: def})})
}

// AppendPollVote sets my vote on a poll: the indices of the options (none withdraws the vote).
func (l *Log) AppendPollVote(c Conv, poll EventID, choices []uint32) ([]byte, EventID, error) {
	ch := normChoices(choices)
	if ch == nil && len(choices) != 0 || len(ch) > MaxPollOptions {
		return nil, EventID{}, ErrBadPoll
	}
	return l.Append(c, Draft{Kind: KindPollVote, Target: poll, Body: encodeBody(&PollVoteBody{Choices: ch})})
}

// AppendPollClose closes my poll.
func (l *Log) AppendPollClose(c Conv, poll EventID) ([]byte, EventID, error) {
	return l.Append(c, Draft{Kind: KindPollClose, Target: poll})
}

// normChoices sorts and de-duplicates; nil for a list that is not ascending-unique after that (an index past the limit).
func normChoices(in []uint32) []uint32 {
	out := append([]uint32(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	w := 0
	for i, c := range out {
		if c >= MaxPollOptions {
			return nil
		}
		if i == 0 || c != out[w-1] {
			out[w] = c
			w++
		}
	}
	return out[:w]
}

func okChoices(ch []uint32) bool {
	if len(ch) > MaxPollOptions {
		return false
	}
	for i, c := range ch {
		if c >= MaxPollOptions || i > 0 && c <= ch[i-1] {
			return false
		}
	}
	return true
}

func (v *View) applyPollVote(choices []uint32, r Reg) {
	parts := make([]string, len(choices))
	for i, c := range choices {
		parts[i] = strconv.FormatUint(uint64(c), 10)
	}
	r.Text, r.On = strings.Join(parts, ","), true
	if v.Votes == nil {
		v.Votes = map[string]Reg{}
	}
	if cur, ok := v.Votes[r.A]; !ok || r.after(cur) {
		v.Votes[r.A] = r
	}
}

func (v *View) applyPollClose(r Reg) {
	if v.Closes == nil {
		v.Closes = map[string]Reg{}
	}
	if cur, ok := v.Closes[r.A]; !ok || r.after(cur) {
		v.Closes[r.A] = r
	}
}

// PollOption is one answer with its tally and who chose it.
type PollOption struct {
	Text  string   `json:"text"`
	Count int      `json:"count"`
	By    []string `json:"by"` // peer ids hex, sorted
}

// PollView is a poll as shown: totals are computed from the log.
type PollView struct {
	Question string       `json:"question"`
	Options  []PollOption `json:"options"`
	Multi    bool         `json:"multi"`
	ClosesAt int64        `json:"closesAt,omitempty"`
	Closed   bool         `json:"closed"`
	Voters   int          `json:"voters"`         // members whose vote counts
	Mine     []int        `json:"mine,omitempty"` // my choices
}

// pollView tallies the poll of v (nil when the message carries none). A vote counts when it names options of this
// poll (one only when the poll is not multiple), was made before the poll was closed by its author or its time ran
// out, and is the member's latest.
func (v *View) pollView(self string) *PollView {
	if v.Poll == nil {
		return nil
	}
	p := v.Poll
	out := &PollView{Question: p.Question, Multi: p.Multi, ClosesAt: p.ClosesAt, Options: make([]PollOption, len(p.Options))}
	for i, o := range p.Options {
		out.Options[i] = PollOption{Text: o, By: []string{}}
	}
	closeReg, closed := v.Closes[v.Author]
	out.Closed = closed
	if p.ClosesAt > 0 && time.Now().UnixMilli() >= p.ClosesAt {
		out.Closed = true // its time is out (only the display; which votes count never depends on the clock of the reader)
	}
	who := make([]string, 0, len(v.Votes))
	for w := range v.Votes {
		who = append(who, w)
	}
	sort.Strings(who)
	for _, w := range who {
		r := v.Votes[w]
		if closed && !closeReg.after(r) || p.ClosesAt > 0 && r.TS >= p.ClosesAt {
			continue // after the close
		}
		var idx []int
		ok := true
		if r.Text != "" {
			for _, s := range strings.Split(r.Text, ",") {
				n, err := strconv.Atoi(s)
				if err != nil || n < 0 || n >= len(p.Options) {
					ok = false
					break
				}
				idx = append(idx, n)
			}
		}
		if !ok || len(idx) > 1 && !p.Multi || len(idx) == 0 {
			continue
		}
		out.Voters++
		for _, n := range idx {
			out.Options[n].Count++
			out.Options[n].By = append(out.Options[n].By, w)
		}
		if w == self {
			out.Mine = idx
		}
	}
	return out
}

func (t *txn) applyPollVote(e *Event, author string, store *[]byte) error {
	if Stripped(e) {
		t.noteBare(e, author)
		return nil // a tombstone of a vote its author has replaced
	}
	var body PollVoteBody
	if err := proto.Unmarshal(e.Body, &body); err != nil || !okChoices(body.Choices) {
		return ErrBadBody
	}
	target := hexRef(e.Target)
	v := t.view(target)
	nr := Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}
	cur, had := v.Votes[author]
	t.supersede(v, KindPollVote, "", cur, had, nr, e, store)
	t.confirmBare(e)
	v.applyPollVote(body.Choices, nr)
	t.touch(target)
	return nil
}

func (t *txn) applyPollClose(e *Event, author string) error {
	if len(e.Body) != 0 {
		return ErrBadBody
	}
	target := hexRef(e.Target)
	t.view(target).applyPollClose(Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs, On: true})
	t.touch(target)
	return nil
}
