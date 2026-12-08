package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// Text search over the local log (CHAT-SEARCH-1). Nothing is written: the query lives only in this call.

// searchSnippet is the width, in characters, of the piece of text shown for a hit.
const searchSnippet = 140

// SearchHit is a message found by ChatSearch, with the chat it is in and a piece of its text.
type SearchHit struct {
	Ref     ChatRef
	Message convlog.Message
	Snippet string
	Marks   [][2]int // rune ranges of Snippet to highlight
}

// SearchPage is a page of hits, newest first; Next is "" at the end.
type SearchPage struct {
	Hits []SearchHit
	Next string
}

// searchSource is one place that is searched: a chat, or one channel of a group.
type searchSource struct {
	ref  ChatRef
	conv convlog.Conv
}

func (s searchSource) key() string { return s.conv.ID.String() + "|" + s.ref.Channel }

// searchCursor is where each source stands: its own cursor, or "-" when it is done. A source not named has not begun.
type searchCursor map[string]string

func encodeSearchCursor(c searchCursor) string {
	if len(c) == 0 {
		return ""
	}
	b, _ := json.Marshal(c)
	return hex.EncodeToString(b)
}

func decodeSearchCursor(s string) (searchCursor, error) {
	c := searchCursor{}
	if s == "" {
		return c, nil
	}
	b, err := hex.DecodeString(s)
	if err != nil || json.Unmarshal(b, &c) != nil {
		return nil, ErrBadMessage
	}
	return c, nil
}

// searchSources lists what a search of everything looks at: the chats of the list, and the text channels of the
// groups this node takes part in (a channel that does not let this node in is left out).
func (a *App) searchSources() ([]searchSource, error) {
	cv, err := a.convs()
	if err != nil {
		return nil, err
	}
	metas, err := cv.Log().Conversations()
	if err != nil {
		return nil, err
	}
	var out []searchSource
	for _, m := range metas {
		c, ok := convOfMeta(m)
		if !ok {
			continue
		}
		e, ok := a.entry(c, m)
		if !ok || e.hidden {
			continue
		}
		out = append(out, a.sourcesOf(cv, c, e.Ref)...)
	}
	return out, nil
}

// sourcesOf is the places of one chat: a direct chat has one; a group has its main space and each text channel.
func (a *App) sourcesOf(cv Convs, c convlog.Conv, ref ChatRef) []searchSource {
	if c.Kind != KindGroup {
		return []searchSource{{ref: ref, conv: c}}
	}
	if !cv.Log().Participant(c, cv.Log().Self()) {
		return nil
	}
	out := []searchSource{{ref: ref, conv: c}}
	for _, ch := range cv.Log().Channels(c) {
		if ch.Voice || ch.Category { // every participant reads every text channel: rights only limit writing
			continue
		}
		r := ref
		r.Channel = ch.ID
		out = append(out, searchSource{ref: r, conv: c})
	}
	return out
}

// ChatSearch looks for query in the text of the log: in one chat (ref; for a group its Channel, "" the main one) or
// in every chat (nil). Hits come newest first, limit at a time; Next resumes the search. It writes nothing.
func (a *App) ChatSearch(ctx context.Context, ref *ChatRef, query, cursor string, limit int) (SearchPage, error) {
	terms := convlog.SearchTerms(query)
	if len(terms) == 0 {
		return SearchPage{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	cv, err := a.convs()
	if err != nil {
		return SearchPage{}, err
	}
	var sources []searchSource
	if ref != nil {
		c, err := a.resolve(ctx, *ref, false)
		if err != nil {
			return SearchPage{}, a.pendingErr(*ref, err)
		}
		if ref.Channel != "" && !hasTextChannel(cv, c, ref.Channel) {
			return SearchPage{}, ErrNoChat // a removed channel, a voice room, one that never was
		}
		sources = []searchSource{{ref: *ref, conv: c}}
	} else if sources, err = a.searchSources(); err != nil {
		return SearchPage{}, err
	}
	cur, err := decodeSearchCursor(cursor)
	if err != nil {
		return SearchPage{}, err
	}

	// each source gives up to limit hits; the newest are taken across them, and a source resumes after the last of its
	// hits that was taken (the ones not taken are found again by the next call)
	type run struct {
		src  searchSource
		hits []convlog.SearchHit
		next string // where the source goes on when every hit here is taken
	}
	var runs []*run
	for _, s := range sources {
		pos := cur[s.key()]
		if pos == "-" {
			continue
		}
		hits, next, err := cv.Log().SearchIn(s.conv, s.ref.Channel, terms, pos, limit)
		if err != nil {
			return SearchPage{}, err
		}
		runs = append(runs, &run{src: s, hits: hits, next: next})
	}
	taken := map[string]int{}
	var page []SearchHit
	for len(page) < limit {
		var best *run
		for _, r := range runs {
			if taken[r.src.key()] >= len(r.hits) {
				continue
			}
			if best == nil || r.hits[taken[r.src.key()]].Message.TS > best.hits[taken[best.src.key()]].Message.TS {
				best = r
			}
		}
		if best == nil {
			break
		}
		h := best.hits[taken[best.src.key()]]
		taken[best.src.key()]++
		page = append(page, a.searchHit(cv, best.src, h.Message, terms))
	}
	sort.SliceStable(page, func(i, j int) bool { return page[i].Message.TS > page[j].Message.TS })

	next := searchCursor{}
	more := false
	for _, r := range runs {
		k, n := r.src.key(), taken[r.src.key()]
		var pos string
		switch {
		case n == 0:
			pos = r.next // no hit was taken: the source goes on past what it scanned
			if len(r.hits) > 0 {
				pos = cur[k] // it had hits that were left: the same place, they come next time
			}
		case n < len(r.hits):
			pos = r.hits[n-1].After
		default:
			pos = r.next
		}
		if n == 0 && len(r.hits) == 0 && r.next == "" || n > 0 && n == len(r.hits) && pos == "" {
			next[k] = "-"
			continue
		}
		next[k] = pos
		more = true
	}
	for k, v := range cur { // sources not asked this time keep their place
		if _, ok := next[k]; !ok {
			next[k] = v
			if v != "-" {
				more = true
			}
		}
	}
	if !more {
		return SearchPage{Hits: page}, nil
	}
	return SearchPage{Hits: page, Next: encodeSearchCursor(next)}, nil
}

func (a *App) searchHit(cv Convs, s searchSource, m convlog.Message, terms []string) SearchHit {
	m = a.dress([]convlog.Message{m})[0]
	text := m.Text
	if text == "" && m.File != nil {
		text = m.File.Name
	}
	marks, _ := convlog.MatchText(text, terms)
	snip, marks := convlog.Snippet(text, marks, searchSnippet)
	return SearchHit{Ref: s.ref, Message: m, Snippet: snip, Marks: marks}
}

// hasTextChannel reports whether channel is a live text channel of the group c.
func hasTextChannel(cv Convs, c convlog.Conv, channel string) bool {
	for _, ch := range cv.Log().Channels(c) {
		if ch.ID == channel {
			return !ch.Voice && !ch.Category
		}
	}
	return false
}
