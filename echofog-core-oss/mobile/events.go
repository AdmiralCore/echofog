package mobile

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// queueSize is how many events wait for a slow OnEvent before the oldest are dropped.
const queueSize = 64

// pump delivers events to the app's OnEvent from one goroutine, in order. emit never blocks: when the
// queue is full the oldest event is dropped, so a slow or stuck callback cannot stop the core
// (platforms.md §1.1: the app is the only caller that can hang). The runtime calls emit from its own
// goroutines.
type pump struct {
	cb      Callbacks
	q       chan string
	done    chan struct{}
	once    sync.Once
	dropped atomic.Int64
	lost    atomic.Bool // an event fell out and the app has not been told yet
}

func newPump(cb Callbacks) *pump {
	p := &pump{cb: cb, q: make(chan string, queueSize), done: make(chan struct{})}
	if cb != nil {
		go p.run()
	}
	return p
}

func (p *pump) run() {
	for {
		select {
		case <-p.done:
			return
		case j := <-p.q:
			if p.lost.Swap(false) {
				p.deliver(resyncEvent())
			}
			p.deliver(j)
		}
	}
}

// deliver calls the app; a panic in the callback is the app's, not the core's.
func (p *pump) deliver(j string) {
	defer func() { _ = recover() }()
	p.cb.OnEvent(j)
}

func (p *pump) emit(j string) {
	if p == nil || p.cb == nil {
		return
	}
	for {
		select {
		case <-p.done:
			return
		case p.q <- j:
			return
		default:
			select {
			case <-p.q:
				p.dropped.Add(1)
				p.lost.Store(true)
			default:
			}
		}
	}
}

// close stops the delivery. It does not wait for a callback that is running.
func (p *pump) close() { p.once.Do(func() { close(p.done) }) }

// An event is one JSON object: source ("node", "app", "chat"), kind, and the fields of its source.
// Addresses, keys, links and message text never appear in a node or app event.
func event(m map[string]any) string {
	b, err := json.Marshal(m)
	if err != nil {
		return `{"source":"mobile","kind":"mobile.bad-event"}`
	}
	return string(b)
}

func nodeEvent(e node.Event) string {
	m := map[string]any{"source": "node", "kind": string(e.Kind), "message": e.Message, "at": e.At.UnixMilli()}
	if e.Background != "" {
		m["background"] = string(e.Background)
		m["closed"] = e.Closed
	}
	return event(m)
}

func noticeEvent(n app.Notice) string {
	m := map[string]any{"source": "app", "kind": "app.notice", "notice": string(n.Kind), "text": n.Text}
	switch n.Kind {
	case app.NoticeDiskLow, app.NoticeDiskFull, app.NoticeDiskOK, app.NoticeLocalLine:
		// the window hears these as the desktop's does
		m["event"], m["data"] = "app:notice", map[string]any{"kind": string(n.Kind), "text": n.Text}
	}
	return event(m)
}

// chatEvent is the signal of a changed chat. Beside the core's own fields it carries the desktop's event name
// and what the window needs to read the data by Call: the reference, the revision and the message IDs. Never a
// text.
func chatEvent(c app.ConvChange) string {
	ref := map[string]string{"kind": c.Ref.Kind, "id": c.Ref.ID, "channel": c.Ref.Channel}
	ids := make([]string, 0, len(c.Messages))
	for _, m := range c.Messages {
		ids = append(ids, m.ID)
	}
	return event(map[string]any{"source": "chat", "kind": "chat.changed", "ref": ref,
		"rev": c.Rev, "reload": c.Reload, "fresh": c.Fresh,
		"event": "conv:change", "data": map[string]any{"ref": ref, "rev": c.Rev, "reload": c.Reload, "ids": ids}})
}

// linkEvent says the way into the network changed; the window reads the status again (the desktop's v2:link).
func linkEvent() string {
	return event(map[string]any{"source": "node", "kind": "link.changed", "event": "v2:link", "data": map[string]any{}})
}

// resyncEvent says events may have been missed: the window reads what it shows again (android-client §2.4).
func resyncEvent() string {
	return event(map[string]any{"source": "mobile", "kind": "events.lost", "event": "efbridge:resync", "data": map[string]any{}})
}

// messageStateEvent is the desktop's message:state: a message of ours moved on. The data is the
// desktop's own: the recipient, the state and, for "stale" and "expired", why.
func messageStateEvent(d v2api.MessageStateDTO) string {
	return event(map[string]any{"source": "chat", "kind": "message.state", "event": "message:state", "data": d})
}

func peerStateEvent(node string, online bool) string {
	return event(map[string]any{"source": "chat", "kind": "peer.state", "event": "peer:state",
		"data": map[string]any{"peer_id": node, "online": online}})
}

// groupSignal is the desktop's group:event for the screens of spaces: the kind, the space and why it was left.
// New messages are told by conv:change; calls are not on the phone. Never a name or a text.
func groupSignal(e v2api.GroupEvent) (string, bool) {
	switch e.Kind {
	case "requests", "members", "added", "removed", "history", "look":
	default:
		return "", false
	}
	data := map[string]any{"kind": e.Kind, "groupId": e.GroupID}
	if e.Kind == "removed" && e.Reason != "" {
		data["reason"] = e.Reason
	}
	return event(map[string]any{"source": "chat", "kind": "group.changed", "event": "group:event", "data": data}), true
}
