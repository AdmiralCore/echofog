package chatpb

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file is the Go side of docs/protocol/v2/telephone.md: the "broken telephone" game in a chat.
// A start and its moves are ordinary chat messages whose metadata carries a "phone" member; the
// proto is unchanged. ParsePhoneMetadata reads one message, ResolvePhone is the judge: the state of
// a game is a pure function of the set of its messages (and of the local time for the time of a
// turn), so any order of arrival gives the same result.

const (
	PhoneVersion = 1

	PhoneMinPlayers = 3
	PhoneMaxPlayers = 8
	PhoneMaxWord    = 40 // characters

	PhoneMaxEntries   = 64 // entries of one game that a receiver reads
	PhoneMaxPerAuthor = 16
	PhoneMaxGames     = 3 // unfinished games of one chat

	// The limit of a turn and the tolerance for the way of the messages (§6), milliseconds.
	PhoneDrawMS = 120_000
	PhoneWordMS = 45_000
	PhoneTolMS  = 10_000

	PhoneStart = "start"
	PhoneDraw  = "draw"
	PhoneWord  = "word"
	PhoneSkip  = "skip"
	PhoneLeave = "leave"
)

// ErrPhone is a game message that is not valid. A sender refuses to send it; a reader shows the text.
var ErrPhone = errors.New("bad game message")

// Phone is the content of one game message.
type Phone struct {
	V       int      `json:"v"`
	K       string   `json:"k"`
	G       string   `json:"g,omitempty"`
	N       int      `json:"n,omitempty"`
	Prev    string   `json:"prev,omitempty"`
	Players []string `json:"players,omitempty"`
	Word    string   `json:"word,omitempty"` // the first word of a start
	W       string   `json:"w,omitempty"`    // the word of a move
	D       *Doodle  `json:"d,omitempty"`
}

// phoneKeys are the keys each kind may have; anything else makes the message void.
var phoneKeys = map[string][]string{
	PhoneStart: {"v", "k", "players", "word"},
	PhoneDraw:  {"v", "k", "g", "n", "prev", "d"},
	PhoneWord:  {"v", "k", "g", "n", "prev", "w"},
	PhoneSkip:  {"v", "k", "g", "n", "prev"},
	PhoneLeave: {"v", "k", "g"},
}

// ParsePhoneMetadata reads the optional game member of a metadata string. ok is false when there is
// none, or when the message is a drawing (a "doodle" member wins): ordinary text. A member that is
// there but void answers ok=false with ErrPhone, so a reader shows the text.
func ParsePhoneMetadata(meta string) (p *Phone, ok bool, err error) {
	if strings.TrimSpace(meta) == "" {
		return nil, false, nil
	}
	var top map[string]json.RawMessage
	if json.Unmarshal([]byte(meta), &top) != nil {
		return nil, false, nil
	}
	raw, found := top["phone"]
	if !found || string(raw) == "null" {
		return nil, false, nil
	}
	if _, isDoodle := top["doodle"]; isDoodle {
		return nil, false, nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil, false, ErrPhone
	}
	var out Phone
	dec := json.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&out) != nil || out.V != PhoneVersion {
		return nil, false, ErrPhone
	}
	allowed, known := phoneKeys[out.K]
	if !known {
		return nil, false, ErrPhone
	}
	for k := range obj {
		if !containsStr(allowed, k) {
			return nil, false, ErrPhone
		}
	}
	if err := validatePhone(&out, len(meta)); err != nil {
		return nil, false, err
	}
	return &out, true, nil
}

func containsStr(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func validPhoneWord(w string) bool {
	if w == "" || strings.TrimSpace(w) != w || utf8.RuneCountInString(w) > PhoneMaxWord || !utf8.ValidString(w) {
		return false
	}
	for _, r := range w {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validatePhone(p *Phone, metaLen int) error {
	switch p.K {
	case PhoneStart:
		if len(p.Players) < PhoneMinPlayers || len(p.Players) > PhoneMaxPlayers || !validPhoneWord(p.Word) {
			return ErrPhone
		}
		seen := map[string]bool{}
		for _, id := range p.Players {
			if !isHex64(id) || seen[id] {
				return ErrPhone
			}
			seen[id] = true
		}
	case PhoneLeave:
		if !isHex32(p.G) {
			return ErrPhone
		}
	default:
		if !isHex32(p.G) || !isHex32(p.Prev) || p.N < 1 || p.N >= PhoneMaxPlayers {
			return ErrPhone
		}
		switch p.K {
		case PhoneDraw:
			if p.D == nil || p.D.Layer != 0 || p.D.Base != "" || p.D.Ref != nil || ValidateDoodle(p.D, metaLen) != nil {
				return ErrPhone
			}
		case PhoneWord:
			if !validPhoneWord(p.W) {
				return ErrPhone
			}
		}
	}
	return nil
}

// PhoneEntry is a game message with its id (32 hex) and author (the node id, 64 hex).
type PhoneEntry struct {
	ID     string
	Author string
	P      *Phone
}

// PhoneItem is one thing of the chain: the first word, a drawing or a word.
type PhoneItem struct {
	ID     string  `json:"id"`
	N      int     `json:"n"` // 0: the start
	Kind   string  `json:"kind"`
	Author string  `json:"author"`
	Word   string  `json:"word,omitempty"`
	Doodle *Doodle `json:"doodle,omitempty"`
}

// PhoneTurn is how one turn went: "done", "pass" (its player passed), "skip" (another player skipped
// it after the time), "left" (its player had left), "open" (it is going on) or "wait" (not yet).
type PhoneTurn struct {
	N      int    `json:"n"`
	Player string `json:"player"`
	Status string `json:"status"`
	ID     string `json:"id,omitempty"`
}

// PhoneOpen is the turn that is going on.
type PhoneOpen struct {
	N        int    `json:"n"`
	Player   string `json:"player"`
	Kind     string `json:"kind"`     // what the player has to make: "draw" or "word"
	On       string `json:"on"`       // the id of the item it builds on
	Prev     string `json:"prev"`     // what a move must name as prev
	OpenedMS int64  `json:"openedMs"` // when this receiver saw the turn start
	LimitMS  int64  `json:"limitMs"`
}

// PhoneState is the whole game as a receiver resolves it.
type PhoneState struct {
	GameID  string      `json:"game"`
	Players []string    `json:"players"`
	Chain   []PhoneItem `json:"chain"`
	Turns   []PhoneTurn `json:"turns"`
	Left    []string    `json:"left,omitempty"`
	Over    bool        `json:"over"`
	Open    *PhoneOpen  `json:"open,omitempty"`
}

// phoneLimit is the time a turn takes for the kind of thing it makes.
func phoneLimit(kind string) int64 {
	if kind == PhoneDraw {
		return PhoneDrawMS
	}
	return PhoneWordMS
}

// ResolvePhone is the judge of docs/protocol/v2/telephone.md §4-§6. start is the start message of the
// game; entries are the messages of its thread (and any others: ones that do not belong are ignored).
// now is the local time in milliseconds and seen tells when this receiver received an entry (false:
// not known, taken as received just now). The result depends on the set of entries, never on their
// order, and on now only through the skips of §6.
func ResolvePhone(start PhoneEntry, entries []PhoneEntry, now int64, seen func(id string) (int64, bool)) (PhoneState, error) {
	if start.P == nil || start.P.K != PhoneStart || len(start.P.Players) < PhoneMinPlayers || start.Author != start.P.Players[0] {
		return PhoneState{}, ErrPhone
	}
	players := start.P.Players
	isPlayer := map[string]bool{}
	for _, p := range players {
		isPlayer[p] = true
	}
	// 1. which entries are read: the players' own, of this game, the smallest ids, bounded
	sorted := make([]PhoneEntry, 0, len(entries))
	for _, e := range entries {
		if e.P == nil || e.ID == start.ID || e.P.G != start.ID || !isPlayer[e.Author] || e.P.K == PhoneStart {
			continue
		}
		sorted = append(sorted, e)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	perAuthor := map[string]int{}
	read := map[string]bool{}
	var used []PhoneEntry
	for _, e := range sorted {
		if read[e.ID] {
			continue
		}
		if len(used) >= PhoneMaxEntries || perAuthor[e.Author] >= PhoneMaxPerAuthor {
			continue
		}
		read[e.ID] = true
		perAuthor[e.Author]++
		used = append(used, e)
	}
	left := map[string]bool{}
	for _, e := range used {
		if e.P.K == PhoneLeave {
			left[e.Author] = true
		}
	}
	nTurns := len(players) - 1
	openAt := func(id string) int64 {
		if t, ok := seen(id); ok {
			return t
		}
		return now
	}
	if seen == nil {
		openAt = func(string) int64 { return now }
	}

	var walk func(n int, prevID, lastKind string) walkResult
	walk = func(n int, prevID, lastKind string) walkResult {
		if n > nTurns {
			return walkResult{}
		}
		player := players[n]
		want := PhoneDraw
		if lastKind == PhoneDraw {
			want = PhoneWord
		}
		var best *walkResult
		var bestE PhoneEntry
		for _, e := range used {
			p := e.P
			if p.K == PhoneLeave || p.N != n || p.Prev != prevID {
				continue
			}
			it := walkStep{turn: PhoneTurn{N: n, Player: player, ID: e.ID}}
			nextKind := lastKind
			switch p.K {
			case PhoneDraw, PhoneWord:
				if e.Author != player || p.K != want {
					continue
				}
				it.turn.Status = "done"
				it.item = &PhoneItem{ID: e.ID, N: n, Kind: p.K, Author: e.Author, Word: p.W, Doodle: p.D}
				nextKind = p.K
			case PhoneSkip:
				if e.Author == player {
					it.turn.Status = "pass"
				} else {
					if now-openAt(prevID) < phoneLimit(want)+PhoneTolMS {
						continue // held until the time is over (§6)
					}
					it.turn.Status = "skip"
				}
			default:
				continue
			}
			sub := walk(n+1, e.ID, nextKind)
			cand := walkResult{steps: append([]walkStep{it}, sub.steps...), count: 1 + sub.count}
			if best == nil || betterWalk(cand, *best, e, bestE) {
				c := cand
				best, bestE = &c, e
			}
		}
		if left[player] {
			// a player who left is passed; a move of theirs, if there is one, wins over this
			sub := walk(n+1, prevID, lastKind)
			cand := walkResult{steps: append([]walkStep{{turn: PhoneTurn{N: n, Player: player, Status: "left"}}}, sub.steps...), count: 1 + sub.count}
			pseudo := PhoneEntry{ID: "", P: &Phone{K: PhoneSkip}}
			if best == nil || betterWalk(cand, *best, pseudo, bestE) {
				best = &cand
			}
		}
		if best == nil {
			return walkResult{}
		}
		return *best
	}

	res := walk(1, start.ID, PhoneWord)
	st := PhoneState{GameID: start.ID, Players: append([]string(nil), players...)}
	st.Chain = append(st.Chain, PhoneItem{ID: start.ID, N: 0, Kind: PhoneWord, Author: players[0], Word: start.P.Word})
	lastKind, lastPrev := PhoneWord, start.ID
	for _, s := range res.steps {
		st.Turns = append(st.Turns, s.turn)
		if s.item != nil {
			st.Chain = append(st.Chain, *s.item)
		}
		switch s.turn.Status {
		case "done":
			lastKind, lastPrev = s.item.Kind, s.turn.ID
		case "pass", "skip":
			lastPrev = s.turn.ID
		}
	}
	for p := range left {
		st.Left = append(st.Left, p)
	}
	sort.Strings(st.Left)
	if len(st.Turns) >= nTurns {
		st.Over = true
	} else {
		n := len(st.Turns) + 1
		want := PhoneDraw
		if lastKind == PhoneDraw {
			want = PhoneWord
		}
		on := start.ID
		if len(st.Chain) > 0 {
			on = st.Chain[len(st.Chain)-1].ID
		}
		st.Open = &PhoneOpen{N: n, Player: players[n], Kind: want, On: on, Prev: lastPrev, OpenedMS: openAt(lastPrev), LimitMS: phoneLimit(want)}
		st.Turns = append(st.Turns, PhoneTurn{N: n, Player: players[n], Status: "open"})
		for k := n + 1; k <= nTurns; k++ {
			st.Turns = append(st.Turns, PhoneTurn{N: k, Player: players[k], Status: "wait"})
		}
	}
	return st, nil
}

type walkStep struct {
	turn PhoneTurn
	item *PhoneItem
}

type walkResult struct {
	steps []walkStep
	count int
}

// betterWalk is the choice of §5: the longer chain, then a move over a skip, then the smaller id.
func betterWalk(a, b walkResult, ea, eb PhoneEntry) bool {
	if a.count != b.count {
		return a.count > b.count
	}
	am, bm := ea.P.K != PhoneSkip, eb.P.K != PhoneSkip
	if am != bm {
		return am
	}
	return ea.ID < eb.ID
}

// AdmitPhoneGames picks which starts of a chat count as games (§4): in the order of their ids, a start
// counts when fewer than PhoneMaxGames earlier counted games are unfinished and its sender has no
// unfinished game of their own. over tells whether a counted game is finished.
func AdmitPhoneGames(starts []PhoneEntry, over func(PhoneEntry) bool) []string {
	s := append([]PhoneEntry(nil), starts...)
	sort.Slice(s, func(i, j int) bool { return s[i].ID < s[j].ID })
	var live []PhoneEntry
	var out []string
	for _, e := range s {
		if e.P == nil || e.P.K != PhoneStart {
			continue
		}
		busy := false
		for _, l := range live {
			if l.Author == e.Author {
				busy = true
			}
		}
		if busy || len(live) >= PhoneMaxGames {
			continue
		}
		out = append(out, e.ID)
		if !over(e) {
			live = append(live, e)
		}
	}
	return out
}
