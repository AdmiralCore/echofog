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

// newMessageEvent is the signal of a new message. The event the app gets is this object with the chat
// added (noticeOfMessage in notify.go): the app reads kind and loud.
const newMessageEvent = `{"kind":"message.new","source":"chat"}`

// newMentionEvent is the same for a message that names the user, or answers in a thread the user
// follows, in a chat the user silenced: the app sounds for it. It says nothing of who or where.
const newMentionEvent = `{"kind":"message.new","source":"chat","loud":true}`

// newRequestEvent is the same for the message request of a stranger, which the app shows quietly.
const newRequestEvent = `{"kind":"message.request","source":"chat"}`

const (
	fetchDefault = 25 * time.Second
	fetchMax     = 120 * time.Second
	// maxNewsAge is how old a message may be and still be news: a mailbox keeps one for 7 days
	// (services.md 5), and the sender's clock may be off by a little.
	maxNewsAge = 7*24*time.Hour + time.Hour
)

// fetchSettle is how long a suspended node stays awake after a fetch: the receipt of what came, and
// what waited to be sent, leave through the outbox, which looks every 2 seconds. A test shortens it.
var fetchSettle = 5 * time.Second

// mailboxes is the part of the runtime a fetch and a change of network use.
type mailboxes interface {
	FetchMailbox(context.Context) error
	WakeMailbox()
}

// mailboxOf gives the node's own; a test puts a fake in its place.
var mailboxOf = func(i *instance) mailboxes { return i.rt }

// newsRules is what says whether a message is news.
type newsRules struct {
	now     func() time.Time
	alert   func(convlog.Message) string // App.ChatAlert: the user's own, mutes, modes, mentions
	blocked func(author string) bool
	// show: the user chose names and text in notifications (off unless chosen). who names an author.
	show func() bool
	who  func(author string) string
}

// signalOf is the signal a change of a chat gives: newMessageEvent, newMentionEvent (the user is named),
// newRequestEvent for a stranger's
// message request (the stranger wrote and the user has not answered), or "". The log calls a message
// new when it first sees it in this run, so that alone is not news: history that comes by sync, or
// an old message whose last reaction is taken back, would be. News is of somebody else, recent, not
// silenced, and unread (a reply in a followed thread is not counted as unread, and is loud). A
// blocked sender gives no signal.
func signalOf(c app.ConvChange, r newsRules) string {
	signal, _ := newsOf(c, r)
	return signal
}

// newsOf is signalOf with the message the signal is about.
func newsOf(c app.ConvChange, r newsRules) (string, convlog.Message) {
	var about convlog.Message
	if c.Conversation.Blocked {
		return "", about
	}
	unread := c.Conversation.Unread > 0 || c.Conversation.Mentions > 0
	oldest := r.now().Add(-maxNewsAge).UnixMilli()
	fresh := make(map[string]bool, len(c.Fresh))
	for _, id := range c.Fresh {
		fresh[id] = true
	}
	signal := ""
	for _, m := range c.Messages {
		if !fresh[m.ID] || m.Mine || m.Legacy || m.Kind == "system" || m.TS < oldest {
			continue
		}
		alert := r.alert(m)
		if alert == app.AlertNone || !unread && (m.Thread == "" || alert != app.AlertLoud) {
			continue
		}
		if r.blocked(m.Author) {
			continue
		}
		if c.Conversation.Asks {
			return newRequestEvent, m
		}
		if alert == app.AlertLoud {
			return newMentionEvent, m
		}
		signal, about = newMessageEvent, m // a later message of the same change may still name the user
	}
	return signal, about
}

// blockedAuthors answers whether the author of a message, named by peer id, is a blocked contact.
// A blocked member of a shared group still writes into its log.
func blockedAuthors(contacts func() ([]app.Contact, error), nodeOf func(string) (string, bool)) func(string) bool {
	return func(peer string) bool {
		node, ok := nodeOf(peer)
		if !ok {
			return false
		}
		list, err := contacts()
		if err != nil {
			return false
		}
		for _, c := range list {
			if c.Node == node {
				return c.Blocked
			}
		}
		return false
	}
}

// onChat passes a change of a chat to the app, followed by the signal of a new message.
func (i *instance) onChat(c app.ConvChange, r newsRules) {
	i.ev.emit(chatEvent(c))
	if signal, m := newsOf(c, r); signal != "" {
		i.ev.emit(noticeOfMessage(signal, c, m, r))
	}
}

// chatSubscriber is onChat; a test watches the subscription through it.
var chatSubscriber = (*instance).onChat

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
	if wanted != node.BackgroundSuspended {
		i.wakeKeeper() // the app may dial again: the entry first
	}
	if wanted == node.BackgroundForeground && before != wanted {
		i.ev.emit(resyncEvent()) // the window may have slept through events
	}
	i.pokeNearby() // the host names no network while the app is not on screen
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

func (i *instance) wantsSuspended() bool {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	return i.wanted == node.BackgroundSuspended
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
	// A process the job started has no session yet, and the mailbox is behind one. The dial gets half
	// the time at most: a silent entry node must not leave none for relays that do answer.
	dialing, dialed := context.WithTimeout(ctx, limit/2)
	inst.keeper.DialAndWait(dialing)
	dialed()
	err = mailboxOf(inst).FetchMailbox(ctx)
	if inst.wantsSuspended() { // some of it may have come even when the fetch failed
		select {
		case <-time.After(fetchSettle):
		case <-ctx.Done():
		}
	}
	return err
}
