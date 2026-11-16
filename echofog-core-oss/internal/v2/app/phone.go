package app

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// The game "broken telephone" of docs/protocol/v2/telephone.md, on the chat of a group. A start and its
// moves are ordinary chat messages; this file is the receiver that judges them (PhoneGame) and the
// sender that refuses what the receivers would drop (checkPhoneSend). Nothing is stored apart from
// the log: the one thing kept in memory is when this node first saw an entry, which is the clock of §6.

var (
	// ErrNotAGame: the message is not the start of a game (or is not one for this receiver).
	ErrNotAGame = errors.New("app: not a game")
	// ErrPhoneBad: a game message that breaks the format or a limit of the spec; it is not sent.
	ErrPhoneBad = errors.New("app: bad game message")
	// ErrPhoneTurn: it is not this account's turn, or the move would not count.
	ErrPhoneTurn = errors.New("app: not your turn in the game")
	// ErrPhoneEarly: the skip of another player's turn before its time is over.
	ErrPhoneEarly = errors.New("app: too early to skip the turn")
)

const (
	phoneThreadPage  = 64
	phoneThreadPages = 4 // 256 messages of a thread are read: more than any honest game has
	phoneHistoryPage = 100
	phoneSeenMax     = 4096
)

// PhoneView is a game as this receiver resolves it.
type PhoneView struct {
	chatpb.PhoneState
	Self  string `json:"self"`  // this node's id
	NowMS int64  `json:"nowMs"` // the clock the times of the state are told in
}

// phoneSeen remembers when this node first saw an entry of a game: the limit of a turn starts there,
// not at the time the sender wrote on the message (§6). Bounded; the oldest are forgotten, and an
// entry that is not remembered counts as seen when it is first read.
type phoneSeen struct {
	mu    sync.Mutex
	at    map[string]int64
	order []string
}

func (s *phoneSeen) note(id string, ms int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.at[id]; ok {
		return t
	}
	if s.at == nil {
		s.at = map[string]int64{}
	}
	if len(s.order) >= phoneSeenMax {
		delete(s.at, s.order[0])
		s.order = s.order[1:]
	}
	s.at[id] = ms
	s.order = append(s.order, id)
	return ms
}

// onChange notes the game messages of a change of the log.
func (s *phoneSeen) onChange(msgs []convlog.Message, ms int64) {
	for _, m := range msgs {
		if m.Metadata != "" && strings.Contains(m.Metadata, `"phone"`) {
			s.note(m.ID, ms)
		}
	}
}

func (a *App) nodeOfAuthor(author string) string {
	if n, ok := a.NodeOfPeer(author); ok {
		return n
	}
	return author
}

// phoneEntry reads a message as a game message; ok is false for any other message, a deleted one, and a void one.
func (a *App) phoneEntry(m convlog.Message) (chatpb.PhoneEntry, bool) {
	if m.Deleted || m.Withheld {
		return chatpb.PhoneEntry{}, false
	}
	p, ok, err := chatpb.ParsePhoneMetadata(m.Metadata)
	if err != nil || !ok {
		return chatpb.PhoneEntry{}, false
	}
	return chatpb.PhoneEntry{ID: m.ID, Author: a.nodeOfAuthor(m.Author), P: p}, true
}

// phoneThread reads the entries of a game: the messages of the thread under its start.
func (a *App) phoneThread(cv Convs, c convlog.Conv, id convlog.EventID) []chatpb.PhoneEntry {
	var out []chatpb.PhoneEntry
	cursor := ""
	for i := 0; i < phoneThreadPages; i++ {
		msgs, next, err := cv.Log().Thread(c, id, cursor, phoneThreadPage)
		if err != nil {
			break
		}
		for _, m := range msgs {
			if e, ok := a.phoneEntry(m); ok {
				out = append(out, e)
			}
		}
		if next == "" || len(msgs) == 0 {
			break
		}
		cursor = next
	}
	return out
}

func (a *App) phoneSeenAt(now int64) func(string) (int64, bool) {
	return func(id string) (int64, bool) { return a.ph.note(id, now), true }
}

// resolvePhone judges one start with its thread.
func (a *App) resolvePhone(cv Convs, c convlog.Conv, start chatpb.PhoneEntry, now int64) (chatpb.PhoneState, error) {
	id, err := convlog.ParseEventID(start.ID)
	if err != nil {
		return chatpb.PhoneState{}, ErrNotAGame
	}
	st, err := chatpb.ResolvePhone(start, a.phoneThread(cv, c, id), now, a.phoneSeenAt(now))
	if err != nil {
		return chatpb.PhoneState{}, ErrNotAGame
	}
	return st, nil
}

// PhoneGame resolves the game whose start has the id game, the way this receiver sees it.
func (a *App) PhoneGame(ctx context.Context, ref ChatRef, game string) (PhoneView, error) {
	if ref.Kind != KindGroup {
		return PhoneView{}, ErrNotAGame
	}
	c, err := a.resolve(ctx, ref, false)
	if err != nil {
		return PhoneView{}, err
	}
	gid, err := requireEvent(game)
	if err != nil {
		return PhoneView{}, ErrNotAGame
	}
	cv, _ := a.convs()
	m, ok := cv.Log().Message(c, gid)
	if !ok {
		return PhoneView{}, ErrNotAGame
	}
	start, ok := a.phoneEntry(m)
	if !ok || start.P.K != chatpb.PhoneStart {
		return PhoneView{}, ErrNotAGame
	}
	now := a.nowT().UnixMilli()

	// which starts of this chat count as games: the older ones that are unfinished take the places (§4)
	starts := []chatpb.PhoneEntry{start}
	cursor := ""
	for i := 0; i < 2; i++ {
		page, next, err := cv.Log().History(c, cursor, phoneHistoryPage)
		if err != nil {
			break
		}
		for _, pm := range page {
			if e, ok := a.phoneEntry(pm); ok && e.P.K == chatpb.PhoneStart && e.ID < start.ID {
				starts = append(starts, e)
			}
		}
		if next == "" || len(page) == 0 {
			break
		}
		cursor = next
	}
	counted := chatpb.AdmitPhoneGames(starts, func(e chatpb.PhoneEntry) bool {
		st, err := a.resolvePhone(cv, c, e, now)
		return err != nil || st.Over
	})
	admitted := false
	for _, id := range counted {
		if id == start.ID {
			admitted = true
		}
	}
	if !admitted {
		return PhoneView{}, ErrNotAGame
	}
	st, err := a.resolvePhone(cv, c, start, now)
	if err != nil {
		return PhoneView{}, err
	}
	return PhoneView{PhoneState: st, Self: a.selfNodeHex(), NowMS: now}, nil
}

// checkPhoneSend refuses a game message that the receivers would not count: the sender follows the
// same rules as the judge, so an honest client never fills a thread with moves that fall away. A
// message without a game member passes.
func (a *App) checkPhoneSend(ctx context.Context, ref ChatRef, req SendReq) error {
	if !strings.Contains(req.Metadata, `"phone"`) {
		return nil
	}
	p, ok, err := chatpb.ParsePhoneMetadata(req.Metadata)
	if err != nil {
		return ErrPhoneBad
	}
	if !ok {
		return nil
	}
	self := a.selfNodeHex()
	if p.K == chatpb.PhoneStart {
		if ref.Kind != KindGroup || req.Thread != "" || req.ReplyTo != "" || p.Players[0] != self {
			return ErrPhoneBad
		}
		members, err := a.GroupMembers(ref.ID)
		if err != nil {
			return err
		}
		in := map[string]bool{}
		for _, m := range members {
			in[m.Node] = true
		}
		for _, pl := range p.Players {
			if !in[pl] {
				return ErrPhoneBad
			}
		}
		return nil
	}
	if ref.Kind != KindGroup || req.Thread == "" || req.Thread != p.G {
		return ErrPhoneBad
	}
	v, err := a.PhoneGame(ctx, ref, p.G)
	if err != nil {
		return ErrPhoneBad
	}
	isPlayer := false
	for _, pl := range v.Players {
		if pl == self {
			isPlayer = true
		}
	}
	if p.K == chatpb.PhoneLeave {
		if !isPlayer {
			return ErrPhoneTurn
		}
		return nil
	}
	o := v.Open
	if o == nil || o.N != p.N || o.Prev != p.Prev {
		return ErrPhoneTurn
	}
	switch p.K {
	case chatpb.PhoneSkip:
		if o.Player == self {
			return nil // a pass
		}
		if !isPlayer {
			return ErrPhoneTurn
		}
		if v.NowMS-o.OpenedMS < o.LimitMS+chatpb.PhoneTolMS {
			return ErrPhoneEarly
		}
	default: // draw, word
		if o.Player != self || o.Kind != p.K {
			return ErrPhoneTurn
		}
	}
	return nil
}
