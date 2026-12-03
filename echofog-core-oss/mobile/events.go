package mobile

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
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
	return event(map[string]any{"source": "app", "kind": "app.notice", "notice": string(n.Kind), "text": n.Text})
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
