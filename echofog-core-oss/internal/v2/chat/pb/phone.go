package chatpb

import "errors"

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
	return nil, false, nil // stub: red tests first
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

// ResolvePhone is the judge of docs/protocol/v2/telephone.md §4-§6. start is the start message of the
// game; entries are the messages of its thread (and any others: ones that do not belong are ignored).
// now is the local time in milliseconds and seen tells when this receiver received an entry (false:
// not known, taken as received just now). The result depends on the set of entries, never on their
// order, and on now only through the skips of §6.
func ResolvePhone(start PhoneEntry, entries []PhoneEntry, now int64, seen func(id string) (int64, bool)) (PhoneState, error) {
	return PhoneState{}, ErrPhone // stub: red tests first
}

// betterWalk is the choice of §5: the longer chain, then a move over a skip, then the smaller id.

// AdmitPhoneGames picks which starts of a chat count as games (§4): in the order of their ids, a start
// counts when fewer than PhoneMaxGames earlier counted games are unfinished and its sender has no
// unfinished game of their own. over tells whether a counted game is finished.
func AdmitPhoneGames(starts []PhoneEntry, over func(PhoneEntry) bool) []string {
	return nil // stub: red tests first
}
