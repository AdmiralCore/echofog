package v2api

import (
	"regexp"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// RingNow is the clock of the ring decision; a test replaces it.
var RingNow = time.Now

const (
	// The two answers of the user's "who may call me" setting that decide alone (the values of pkg/node.WhoNobody and
	// WhoEveryone: the shared package must not import the protocol-1 node; a facade test keeps them equal).
	WhoNobody   = "nobody"
	WhoEveryone = "everyone"
	// WhoContacts is the default answer: whoever is not a message request rings.
	WhoContacts = "contacts"

	// ringWindow is how old an invitation may be and still ring (generous for clocks that differ).
	ringWindow = 2 * time.Minute
	// ringSeen bounds the invitations remembered so that one rings once.
	ringSeen = 512
)

var (
	inviteSecret = regexp.MustCompile(`^call_[0-9a-f]{64}$`) // call.NewInviteSecret
	inviteNode   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ringable: an invitation is a message, and a sender may write anything where its two parts belong. Only
// identifiers ring, so that no text or address of a message becomes a field of an event of a call.
func ringable(callID, coordinator string) bool {
	return (inviteSecret.MatchString(callID) || door.ValidID(callID)) && inviteNode.MatchString(coordinator)
}

// WatchCalls (re)subscribes the ring watcher to the chats.
func (b *MsgBackend) WatchCalls(cb func(IncomingCall), who func() string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancelRing != nil {
		b.cancelRing()
		b.cancelRing = nil
	}
	if cb == nil {
		return
	}
	r := &ringer{b: b, cb: cb, who: who, seen: map[string]bool{}}
	b.cancelRing = b.app.SubscribeChats(r.change)
}

type ringer struct {
	b   *MsgBackend
	cb  func(IncomingCall)
	who func() string

	mu    sync.Mutex
	seen  map[string]bool
	order []string
}

// first reports whether id has not been seen, and remembers it.
func (r *ringer) first(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id == "" || r.seen[id] {
		return false
	}
	r.seen[id] = true
	r.order = append(r.order, id)
	if len(r.order) > ringSeen {
		delete(r.seen, r.order[0])
		r.order = r.order[1:]
	}
	return true
}

func (r *ringer) allowed(c app.ConvChange) bool {
	if c.Conversation.Blocked {
		return false
	}
	switch r.who() {
	case WhoNobody:
		return false
	case WhoEveryone:
		return true
	default:
		return !c.Conversation.Request
	}
}

func (r *ringer) change(c app.ConvChange) {
	if c.Ref.Kind != app.KindDM {
		return
	}
	for _, m := range c.Messages {
		if m.Mine || m.Deleted {
			continue
		}
		id, coord, ok := ParseCallInvite(m.Text)
		if !ok || !ringable(id, coord) || !r.first(m.ID) || !r.allowed(c) {
			continue
		}
		from := r.b.names().of(m.Author)
		r.cb(IncomingCall{CallID: id, Coordinator: coord, From: from, Timestamp: m.TS,
			Missed: RingNow().Sub(time.UnixMilli(m.TS)) > ringWindow})
	}
}
