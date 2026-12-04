package app

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// Who may write a direct message (the setting "who can write to me") and the bounds of message requests.
// Both are applied to what comes in, before the conversation engine sees it. A refusal is silence, the same
// a blocked contact meets: nothing is written and nothing is answered.

const (
	// WritersContacts is the value of the setting that lets only contacts write.
	WritersContacts = "contacts"
	// MaxRequestChats bounds the message requests kept; MaxRequestMessages what one holds until it is accepted.
	MaxRequestChats    = 100
	MaxRequestMessages = 50

	// requestBytes is more than the events of a full request take, so that all of them are counted.
	requestBytes = 4 << 20
	// dropEvery is how often at most the log says that messages of one kind of refusal were dropped.
	dropEvery = time.Minute

	dropContactsOnly = "contacts-only"
	dropUnknown      = "unknown-sender"
	dropFull         = "request-full"
	dropEvicted      = "request-evicted"

	// keyRequestSeen + node holds when a request first appeared here, in ms of this device's clock.
	keyRequestSeen = "app/request-seen/"
)

type gate struct {
	who atomic.Pointer[func() string]

	mu    sync.Mutex
	drops map[string]*dropped
	last  uint64 // the latest mark given to a request
}

type dropped struct {
	said  time.Time
	count int
}

// note counts a refusal and says so in the log, at most once a minute for a reason, naming nobody.
func (g *gate) note(now time.Time, reason string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.drops == nil {
		g.drops = map[string]*dropped{}
	}
	d := g.drops[reason]
	if d == nil {
		d = &dropped{}
		g.drops[reason] = d
	}
	d.count++
	if !d.said.IsZero() && now.Sub(d.said) < dropEvery {
		return
	}
	slog.Info("incoming message dropped", "reason", reason, "count", d.count)
	d.said, d.count = now, 0
}

// SetMessagePolicy tells the app where to read who may write; nil: everyone. It is asked for every message
// of somebody outside the contacts, so a change of the setting holds from the next one.
func (a *App) SetMessagePolicy(who func() string) {
	if who == nil {
		a.gate.who.Store(nil)
		return
	}
	a.gate.who.Store(&who)
}

func (a *App) contactsOnly() bool {
	who := a.gate.who.Load()
	return who != nil && (*who)() == WritersContacts
}

// allowedBySpace: the account allowed the members of its spaces to add it, and pub is one of them.
func (a *App) allowedBySpace(l *convlog.Log, pub [32]byte) bool {
	if !a.AllowContactFromSpaces() || a.cfg.Groups == nil {
		return false
	}
	peer := types.PeerPubKeyToID(pub)
	for _, c := range a.cfg.Groups.SharedGroups(pub) {
		if l.Participant(c, l.Self()) && l.Participant(c, peer) {
			return true
		}
	}
	return false
}

// admit weighs a log event or a sync message of an account. A contact, and somebody whose direct chat holds
// events of this account, pass as they are, and so does everything of a space. Of anybody else, what belongs
// to the direct chat is dropped when only contacts may write, and otherwise held to the room of a request.
// It returns what the engine is to see (nil: nothing) and whether it may begin a new request.
func (a *App) admit(ctx context.Context, from [32]byte, pm *chatpb.PersonalMessageProto) (*chatpb.PersonalMessageProto, bool) {
	ev, sy := pm.GetConvEvent(), pm.GetConvSync()
	if len(ev) == 0 && len(sy) == 0 {
		return pm, false
	}
	if err := a.contactOK(from); err == nil || errors.Is(err, ErrBlocked) {
		return pm, false
	}
	cv, err := a.convs()
	if err != nil {
		return pm, false
	}
	l := cv.Log()
	var pub [32]byte
	known := false
	if a.cfg.PubOf != nil {
		pub, err = a.cfg.PubOf(ctx, from)
		known = err == nil && convsync.NodeOf(pub) == from
	}
	var dm convlog.Conv
	held := 0
	if known {
		dm = cv.DM(pub)
		if l.AuthorSeq(dm, l.Self()) > 0 {
			return pm, false
		}
		held = len(l.Export(dm, requestBytes))
	}
	closed := a.contactsOnly() && !(known && a.allowedBySpace(l, pub))
	space := func(id []byte) bool {
		var c convlog.ConvID
		return len(id) == len(c) && a.isGroupConv(convlog.ConvID(id))
	}
	refuse := func(reason string) (*chatpb.PersonalMessageProto, bool) {
		a.gate.note(a.cfg.Clock.Now(), reason)
		return nil, false
	}
	// direct says what to do with a message about one conversation that is no space; pass: go on to weigh it
	direct := func(id []byte) (pass bool, reason string) {
		switch {
		case closed:
			return false, dropContactsOnly
		case !known:
			return false, dropUnknown
		case string(id) != string(dm.ID[:]):
			return false, dropUnknown // a conversation that is not ours with them
		}
		return true, ""
	}
	if len(ev) > 0 {
		cid, ok := convlog.PeekConv(ev)
		if !ok || a.isGroupConv(cid) {
			return pm, false
		}
		if pass, reason := direct(cid[:]); !pass {
			return refuse(reason)
		}
		if held >= MaxRequestMessages {
			return refuse(dropFull)
		}
		return pm, held == 0
	}
	m, err := convlog.DecodeSync(sy)
	if err != nil {
		return pm, false
	}
	switch x := m.M.(type) {
	case *convlog.Sync_Hello:
		if !closed {
			return pm, false
		}
		var keep []*convlog.HelloItem
		for _, it := range x.Hello.GetItems() {
			if space(it.GetConv()) {
				keep = append(keep, it)
			}
		}
		if len(keep) == len(x.Hello.GetItems()) {
			return pm, false
		}
		if len(keep) == 0 {
			return refuse(dropContactsOnly)
		}
		return withSync(pm, &convlog.Sync{M: &convlog.Sync_Hello{Hello: &convlog.Hello{Items: keep}}}), false
	case *convlog.Sync_Ihave:
		if space(x.Ihave.GetConv()) {
			return pm, false
		}
		if pass, reason := direct(x.Ihave.GetConv()); !pass {
			return refuse(reason)
		}
	case *convlog.Sync_Want:
		if space(x.Want.GetConv()) {
			return pm, false
		}
		if pass, reason := direct(x.Want.GetConv()); !pass {
			return refuse(reason)
		}
	case *convlog.Sync_Events:
		if space(x.Events.GetConv()) {
			return pm, false
		}
		if pass, reason := direct(x.Events.GetConv()); !pass {
			return refuse(reason)
		}
		room := MaxRequestMessages - held
		var keep [][]byte
		for _, raw := range x.Events.GetEvents() {
			_, id, err := convlog.Decode(raw)
			switch {
			case err != nil:
			case l.Accepted(dm, id):
				keep = append(keep, raw)
			case room > 0:
				keep = append(keep, raw)
				room--
			default:
				a.gate.note(a.cfg.Clock.Now(), dropFull)
			}
		}
		if len(keep) == 0 {
			return nil, false
		}
		return withSync(pm, &convlog.Sync{M: &convlog.Sync_Events{Events: &convlog.Events{Conv: x.Events.GetConv(), Events: keep,
			More: x.Events.GetMore()}}}), held == 0
	}
	return pm, false
}

// withSync is pm with another sync message; nil when it cannot be written.
func withSync(pm *chatpb.PersonalMessageProto, m *convlog.Sync) *chatpb.PersonalMessageProto {
	b, err := convlog.EncodeSync(m)
	if err != nil {
		return nil
	}
	out := proto.Clone(pm).(*chatpb.PersonalMessageProto)
	out.ConvSync = b
	return out
}

// markRequest keeps when the request of node first appeared: by the clock of this device, never by a date the
// sender wrote. Marks only grow, so that two of one millisecond keep their order.
func (a *App) markRequest(node string) {
	key := []byte(keyRequestSeen + node)
	if ok, err := a.cfg.Store.Has(key); err != nil || ok {
		return
	}
	a.gate.mu.Lock()
	a.gate.last = max(a.gate.last+1, uint64(a.cfg.Clock.Now().UnixMilli()))
	v := binary.BigEndian.AppendUint64(nil, a.gate.last)
	a.gate.mu.Unlock()
	if err := a.cfg.Store.Put(key, v); err != nil {
		slog.Warn("keeping the time of a message request failed", "err", err)
	}
}

// requestSeen is the mark of the request of node; 0, the oldest, when there is none.
func (a *App) requestSeen(node string) uint64 {
	v, err := a.cfg.Store.Get([]byte(keyRequestSeen + node))
	if err != nil || len(v) != 8 {
		return 0
	}
	return binary.BigEndian.Uint64(v)
}

// trimRequests keeps the MaxRequestChats requests that appeared last; a chat that holds events of this account
// is no request and is never touched.
func (a *App) trimRequests() {
	reqs, err := a.Requests()
	if err != nil || len(reqs) <= MaxRequestChats {
		return
	}
	seen := make(map[string]uint64, len(reqs))
	for _, e := range reqs {
		seen[e.Ref.ID] = a.requestSeen(e.Ref.ID)
	}
	sort.SliceStable(reqs, func(i, j int) bool { return seen[reqs[i].Ref.ID] > seen[reqs[j].Ref.ID] })
	for _, e := range reqs[MaxRequestChats:] {
		if a.dropRequest(e) == nil {
			a.gate.note(a.cfg.Clock.Now(), dropEvicted)
		}
	}
}

// DismissRequests removes every message request, as DismissRequest does one, and reports how many.
func (a *App) DismissRequests() (int, error) {
	reqs, err := a.Requests()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range reqs {
		if err := a.dropRequest(e); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
