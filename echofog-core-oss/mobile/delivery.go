package mobile

import (
	"context"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// Delivery without a push service (docs/design/android-client.md §3): the app runs one fetch of the
// mailbox from a scheduled job, and shows a notification when an event says a message came.

// newMessageEvent is the whole event: it holds nothing of the message, not even its chat. The app
// compares the text.
const newMessageEvent = `{"kind":"message.new","source":"chat"}`

const (
	fetchDefault = 25 * time.Second
	fetchMax     = 120 * time.Second
)

// The calls into the runtime that a test replaces.
var (
	fetchMailbox = func(ctx context.Context, rt *node.Runtime) error { return rt.FetchMailbox(ctx) }
	wakeMailbox  = func(rt *node.Runtime) { rt.WakeMailbox() }
)

// announces says whether a change brings a message to tell the user about: one that is new to the
// reader, of somebody else, and that the chat's settings do not silence (alert: App.ChatAlert).
func announces(c app.ConvChange, r newsRules) bool {
	alert := r.alert
	fresh := make(map[string]bool, len(c.Fresh))
	for _, id := range c.Fresh {
		fresh[id] = true
	}
	for _, m := range c.Messages {
		if !fresh[m.ID] || m.Mine || m.Legacy || m.Kind == "system" {
			continue
		}
		if alert(m) != app.AlertNone {
			return true
		}
	}
	return false
}

// onChat passes a change of a chat to the app, followed by the signal of a new message.
func (i *instance) onChat(c app.ConvChange, r newsRules) {
	i.ev.emit(chatEvent(c))
	if announces(c, r) {
		i.ev.emit(newMessageEvent)
	}
}

// setState keeps the state the app asks for and tells the runtime.
func (i *instance) setState(wanted node.Background) error {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	before := i.wanted
	i.wanted = wanted
	if err := i.applyState(); err != nil {
		i.wanted = before
		return err
	}
	return nil
}

// applyState gives the runtime the wanted state; while a fetch runs, a suspended node is lifted to
// limited, since a suspended one dials nothing. The caller holds stateMu.
func (i *instance) applyState() error {
	state := i.wanted
	if state == node.BackgroundSuspended && i.fetching > 0 {
		state = node.BackgroundLimited
	}
	return i.rt.SetBackground(state)
}

func (i *instance) countFetch(by int) error {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	i.fetching += by
	return i.applyState()
}

// FetchOnce fetches the mailbox once and returns when that is done: for a job the system schedules
// while the app keeps no connection. timeoutSeconds is the time it may take (25 when not positive,
// at most 120). The state set by Background holds again afterwards. New messages arrive as events.
// Stop waits for a fetch in flight.
func FetchOnce(timeoutSeconds int) error {
	inst, release, err := use()
	if err != nil {
		return err
	}
	defer release()
	limit := time.Duration(min(timeoutSeconds, int(fetchMax/time.Second))) * time.Second
	if limit <= 0 {
		limit = fetchDefault
	}
	if err := inst.countFetch(1); err != nil {
		return err
	}
	defer func() { _ = inst.countFetch(-1) }()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return fetchMailbox(ctx, inst.rt)
}

// newsRules is what says whether a message is news.
type newsRules struct {
	now     func() time.Time
	alert   func(convlog.Message) string
	blocked func(author string) bool
}

// blockedAuthors is a stub: the tests come first.
func blockedAuthors(func() ([]app.Contact, error), func(string) (string, bool)) func(string) bool {
	return func(string) bool { return false }
}

// chatSubscriber is a stub: the tests come first.
var chatSubscriber = (*instance).onChat

// mailboxes is a stub: the tests come first.
type mailboxes interface {
	FetchMailbox(context.Context) error
	WakeMailbox()
}

var mailboxOf = func(*instance) mailboxes { return nil }

// fetchSettle is a stub: the tests come first.
var fetchSettle = 5 * time.Second
