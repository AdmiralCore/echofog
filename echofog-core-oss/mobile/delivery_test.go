package mobile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// The app compares this text to know when to show "New message" (Alerts.java holds the same).
func TestNewMessageEventIsAFixedSignal(t *testing.T) {
	if newMessageEvent != `{"kind":"message.new","source":"chat"}` {
		t.Fatalf("the event is %s", newMessageEvent)
	}
}

// A change of a chat with one unread message in it; messages without a time are of now.
func change(fresh []string, msgs ...convlog.Message) app.ConvChange {
	for i := range msgs {
		if msgs[i].TS == 0 {
			msgs[i].TS = time.Now().UnixMilli()
		}
	}
	return app.ConvChange{Ref: app.ChatRef{Kind: "dm", ID: "x"}, Conversation: app.ConvEntry{Unread: 1},
		Messages: msgs, Fresh: fresh, Rev: 1}
}

// announces says whether a change rings as a new message.
func announces(c app.ConvChange, r newsRules) bool {
	s := signalOf(c, r)
	return s == newMessageEvent || s == newMentionEvent
}

// rules are the news rules with a given alert and nobody blocked.
// isNewMessage: the signal of a plain new message, alone or with its chat after it.
func isNewMessage(e string) bool {
	return e == newMessageEvent || strings.HasPrefix(e, strings.TrimSuffix(newMessageEvent, "}")+",") && !strings.Contains(e, `,"loud":true`)
}

// isAnyMessage: any signal of a new message, a mention too.
func isAnyMessage(e string) bool { return strings.HasPrefix(e, `{"kind":"message.new",`) }

func rules(alert func(convlog.Message) string) newsRules {
	return newsRules{now: time.Now, alert: alert, blocked: func(string) bool { return false }}
}

func TestWhatAnnouncesANewMessage(t *testing.T) {
	loud := func(m convlog.Message) string {
		switch m.Text {
		case "silenced":
			return app.AlertNone
		case "named":
			return app.AlertLoud
		}
		return app.AlertQuiet
	}
	msg := func(id, text string, edit func(*convlog.Message)) convlog.Message {
		m := convlog.Message{ID: id, Text: text, Kind: "text"}
		if edit != nil {
			edit(&m)
		}
		return m
	}
	for what, tc := range map[string]struct {
		c    app.ConvChange
		want bool
	}{
		"a message of another":    {change([]string{"1"}, msg("1", "hi", nil)), true},
		"one that names me":       {change([]string{"1"}, msg("1", "named", nil)), true},
		"my own":                  {change([]string{"1"}, msg("1", "hi", func(m *convlog.Message) { m.Mine = true })), false},
		"a line of the app":       {change([]string{"1"}, msg("1", "hi", func(m *convlog.Message) { m.Kind = "system" })), false},
		"history of the old kind": {change([]string{"1"}, msg("1", "hi", func(m *convlog.Message) { m.Legacy = true })), false},
		"a silenced chat":         {change([]string{"1"}, msg("1", "silenced", nil)), false},
		"not new (an edit)":       {change(nil, msg("1", "hi", nil)), false},
		"new id without message":  {change([]string{"2"}, msg("1", "hi", nil)), false},
		"one of two is for me": {change([]string{"1", "2"},
			msg("1", "hi", func(m *convlog.Message) { m.Mine = true }), msg("2", "hi", nil)), true},
	} {
		if got := announces(tc.c, rules(loud)); got != tc.want {
			t.Errorf("%s: announces = %v, want %v", what, got, tc.want)
		}
	}
}

// fakeMailbox stands for the runtime's mailbox in a test.
type fakeMailbox struct {
	fetch func(context.Context) error
	woken *int
}

func (f fakeMailbox) FetchMailbox(ctx context.Context) error { return f.fetch(ctx) }
func (f fakeMailbox) WakeMailbox()                           { *f.woken++ }

// fakeFetch replaces the node's mailbox for one test; the result counts the wakes.
func fakeFetch(t *testing.T, fetch func(context.Context, *node.Runtime) error) *int {
	t.Helper()
	woken := new(int)
	old := mailboxOf
	mailboxOf = func(i *instance) mailboxes {
		return fakeMailbox{fetch: func(ctx context.Context) error { return fetch(ctx, i.rt) }, woken: woken}
	}
	t.Cleanup(func() { mailboxOf = old })
	return woken
}

// fetches records the state each fetch ran in.
func fetches(t *testing.T, during func()) *[]node.Background {
	t.Helper()
	seen := &[]node.Background{}
	fakeFetch(t, func(ctx context.Context, rt *node.Runtime) error {
		*seen = append(*seen, rt.Background())
		if _, ok := ctx.Deadline(); !ok {
			return errors.New("a fetch without a time limit")
		}
		if during != nil {
			during()
		}
		return nil
	})
	return seen
}

// The checks of delivery that need a node share one: on Windows a test binary that starts many nodes
// runs out of locked memory (each keeps pages locked).
func TestDeliveryOnARunningNode(t *testing.T) {
	settle := fetchSettle
	fetchSettle = 0 // the checks of states do not wait
	defer func() { fetchSettle = settle }()
	if err := FetchOnce(5); !errors.Is(err, errNotStarted) {
		t.Fatalf("FetchOnce before Start: %v", err)
	}
	cb := newAppCallbacks()
	// A Start that fails, here after the store is open, closes what it opened: the node below starts
	// in the same data directory.
	dir, ss := t.TempDir(), &xorStore{}
	if err := Start(`{"data_dir":`+quote(dir)+`,"background":"asleep"}`, cb, ss); err == nil {
		_ = Stop()
		t.Fatal("Start took an unknown state")
	}
	// A scheduled job starts the core with nothing on screen: it starts in the state it is given.
	startApp(t, dir, cb, ss, `,"background":"suspended"`)
	defer Stop()
	if got := cur.rt.Background(); got != node.BackgroundSuspended {
		t.Fatalf("started in %q, want suspended", got)
	}
	run := func(name string, check func(t *testing.T)) {
		t.Run(name, func(t *testing.T) {
			if err := Background("foreground"); err != nil {
				t.Fatal(err)
			}
			cb.mu.Lock()
			cb.events = nil
			cb.mu.Unlock()
			check(t)
		})
	}
	// A chat change reaches the app as it did, followed by the signal when it brings a message to announce.
	// Neither carries the message.
	run("a chat change emits the signal", func(t *testing.T) {
		quiet := func(convlog.Message) string { return app.AlertQuiet }
		cur.onChat(change([]string{"1"}, convlog.Message{ID: "1", Text: "my secret", Kind: "text", Mine: true}), rules(quiet))
		cur.onChat(change([]string{"2"}, convlog.Message{ID: "2", Text: "their secret", Kind: "text"}), rules(quiet))
		waitEvent(t, cb, "message.new")
		cb.mu.Lock()
		defer cb.mu.Unlock()
		signals := 0
		for _, e := range cb.events {
			if isNewMessage(e) {
				signals++
			}
			if strings.Contains(e, "secret") {
				t.Errorf("an event carries a message: %s", e)
			}
		}
		if signals != 1 {
			t.Fatalf("%d signals for one message of another and one of mine; events %v", signals, cb.events)
		}
	})
	// The subscription is wired through onChat, and asking the app how loud a message is from inside it
	// does not block: the user's own message in a real group makes no signal.
	run("my own message in a real chat makes no signal", func(t *testing.T) {
		var handled atomic.Int32
		old := chatSubscriber
		chatSubscriber = func(i *instance, c app.ConvChange, r newsRules) {
			handled.Add(1)
			old(i, c, r)
		}
		defer func() { chatSubscriber = old }()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		g, err := cur.app.CreateGroup(ctx, "room", "", app.GroupPrivate)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cur.app.ChatSend(ctx, app.ChatRef{Kind: "group", ID: g.ID}, app.SendReq{Text: "mine"}); err != nil {
			t.Fatal(err)
		}
		waitEvent(t, cb, "chat.changed")
		time.Sleep(300 * time.Millisecond) // the signal would follow its change at once
		cb.mu.Lock()
		defer cb.mu.Unlock()
		if slices.ContainsFunc(cb.events, isAnyMessage) {
			t.Fatalf("my own message is announced: %v", cb.events)
		}
		if got := handled.Load(); got == 0 {
			t.Fatal("the subscription of the chats does not go through onChat: nothing would be announced")
		}
	})
	// A scheduled job: a suspended node may dial for the fetch, and is suspended again afterwards.
	run("without a test in the way the mailbox is the node's own", func(t *testing.T) {
		if got := mailboxOf(cur); got != mailboxes(cur.rt) {
			t.Fatalf("mailboxOf gives %T", got)
		}
	})
	run("a fetch lifts a suspended node", func(t *testing.T) {
		seen := fetches(t, nil)
		if err := Background("suspended"); err != nil {
			t.Fatal(err)
		}
		if err := FetchOnce(5); err != nil {
			t.Fatal(err)
		}
		if want := []node.Background{node.BackgroundLimited}; !slices.Equal(*seen, want) {
			t.Fatalf("the fetch ran in %v, want %v", *seen, want)
		}
		if got := cur.rt.Background(); got != node.BackgroundSuspended {
			t.Fatalf("after the fetch: %q, want suspended", got)
		}
	})
	// What the app says while a fetch runs wins: the window may open in the middle of a job.
	run("a suspended node stays awake a moment after a fetch", func(t *testing.T) {
		fakeFetch(t, func(context.Context, *node.Runtime) error { return nil })
		old := fetchSettle
		fetchSettle = 1500 * time.Millisecond
		defer func() { fetchSettle = old }()
		if err := Background("suspended"); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		start := time.Now()
		go func() { done <- FetchOnce(20) }()
		time.Sleep(500 * time.Millisecond)
		if got := cur.rt.Background(); got != node.BackgroundLimited {
			t.Fatalf("right after the fetch the node is %q: the receipt of what came cannot leave", got)
		}
		if err := within(t, done, "FetchOnce"); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took < fetchSettle {
			t.Fatalf("FetchOnce took %v", took)
		}
		if got := cur.rt.Background(); got != node.BackgroundSuspended {
			t.Fatalf("afterwards: %q", got)
		}
		// the time limit of the caller wins over the moment
		fetchSettle = time.Minute
		start = time.Now()
		if err := FetchOnce(1); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Fatalf("FetchOnce(1) took %v", took)
		}
		// in the foreground nothing is about to be closed: no waiting
		if err := Background("foreground"); err != nil {
			t.Fatal(err)
		}
		start = time.Now()
		if err := FetchOnce(20); err != nil || time.Since(start) > 5*time.Second {
			t.Fatalf("a fetch in the foreground waited %v, %v", time.Since(start), err)
		}
	})
	run("a state set during a fetch stays", func(t *testing.T) {
		during := ""
		fetches(t, func() {
			if during != "" {
				if err := Background(during); err != nil {
					t.Error(err)
				}
			}
		})
		for _, tc := range []struct{ before, during, after string }{
			{"suspended", "foreground", "foreground"},
			{"foreground", "", "foreground"},
			{"limited", "suspended", "suspended"},
			{"suspended", "limited", "limited"},
		} {
			during = ""
			if err := Background(tc.before); err != nil {
				t.Fatal(err)
			}
			during = tc.during
			if err := FetchOnce(5); err != nil {
				t.Fatal(err)
			}
			if got := string(cur.rt.Background()); got != tc.after {
				t.Errorf("%+v: the node is %q", tc, got)
			}
		}
		during = ""
		if err := Background("sleeping"); err == nil {
			t.Fatal("an unknown state was accepted")
		}
		if err := FetchOnce(5); err != nil || cur.rt.Background() != node.BackgroundLimited {
			t.Fatalf("a refused state changed what is restored: %q, %v", cur.rt.Background(), err)
		}
	})
	// Two fetches at once: the node is suspended again only when the last one is over.
	run("overlapping fetches keep the node awake", func(t *testing.T) {
		if err := Background("suspended"); err != nil {
			t.Fatal(err)
		}
		entered, gate := make(chan struct{}, 2), make(chan struct{})
		fakeFetch(t, func(context.Context, *node.Runtime) error {
			entered <- struct{}{}
			<-gate
			return nil
		})
		var once sync.Once
		open := func() { once.Do(func() { close(gate) }) }
		defer open() // a failed check must not leave a fetch that Stop would wait for
		done := make(chan error, 2)
		go func() { done <- FetchOnce(30) }()
		go func() { done <- FetchOnce(30) }()
		<-entered
		<-entered
		gate <- struct{}{}
		within(t, done, "the first fetch")
		if got := cur.rt.Background(); got != node.BackgroundLimited {
			t.Fatalf("one fetch still runs and the node is %q", got)
		}
		open()
		within(t, done, "the second fetch")
		if got := cur.rt.Background(); got != node.BackgroundSuspended {
			t.Fatalf("after both: %q", got)
		}
	})
	run("a failed fetch and the time limit", func(t *testing.T) {
		var left []time.Duration
		fakeFetch(t, func(ctx context.Context, _ *node.Runtime) error {
			end, _ := ctx.Deadline()
			left = append(left, time.Until(end).Round(time.Second))
			return errors.New("no relay")
		})
		if err := Background("suspended"); err != nil {
			t.Fatal(err)
		}
		for _, seconds := range []int{7, 0, -1, 100000} {
			if err := FetchOnce(seconds); err == nil || err.Error() != "no relay" {
				t.Fatalf("FetchOnce(%d) = %v, want the error of the fetch", seconds, err)
			}
		}
		want := []time.Duration{7 * time.Second, 25 * time.Second, 25 * time.Second, 120 * time.Second}
		if !slices.Equal(left, want) {
			t.Fatalf("time limits %v, want %v", left, want)
		}
		if got := cur.rt.Background(); got != node.BackgroundSuspended {
			t.Fatalf("after a failed fetch: %q", got)
		}
	})
	// After a change of network the fetch loop may be in a long pause that failures of the old one made.
	run("a network change wakes the mailbox", func(t *testing.T) {
		woken := fakeFetch(t, func(context.Context, *node.Runtime) error { return nil })
		if err := NetworkChanged(); err != nil {
			t.Fatal(err)
		}
		if *woken != 1 {
			t.Fatalf("the mailbox was woken %d times", *woken)
		}
	})
}

// The log calls a message new when it sees it for the first time in this run, so history that comes by
// sync, or an old message after a reaction is taken back, looks new too. What the user is told is news.
func TestOnlyNewsIsAnnounced(t *testing.T) {
	quiet := func(convlog.Message) string { return app.AlertQuiet }
	loud := func(convlog.Message) string { return app.AlertLoud }
	one := func(edit func(*app.ConvChange)) app.ConvChange {
		c := change([]string{"1"}, convlog.Message{ID: "1", Text: "hi", Kind: "text", Author: "them"})
		if edit != nil {
			edit(&c)
		}
		return c
	}
	at := func(age time.Duration) func(*app.ConvChange) {
		return func(c *app.ConvChange) { c.Messages[0].TS = time.Now().Add(-age).UnixMilli() }
	}
	read := func(c *app.ConvChange) { c.Conversation.Unread = 0 }
	thread := func(c *app.ConvChange) { c.Conversation.Unread = 0; c.Messages[0].Thread = "root" }
	for what, tc := range map[string]struct {
		c     app.ConvChange
		alert func(convlog.Message) string
		want  bool
	}{
		"mail that waited six days":        {one(at(6 * 24 * time.Hour)), quiet, true},
		"history of last month":            {one(at(30 * 24 * time.Hour)), quiet, false},
		"old history that names me":        {one(at(30 * 24 * time.Hour)), loud, false},
		"everything is read":               {one(read), quiet, false},
		"read, and loud outside a thread":  {one(read), loud, false},
		"a reply in a followed thread":     {one(thread), loud, true},
		"a reply in a thread not followed": {one(thread), quiet, false},
		"a message request of a stranger":  {one(func(c *app.ConvChange) { c.Conversation.Request, c.Conversation.Asks = true, true }), loud, false},
		"the chat of a blocked contact":    {one(func(c *app.ConvChange) { c.Conversation.Blocked = true }), loud, false},
		"a message without a time":         {one(func(c *app.ConvChange) { c.Messages[0].TS = 0 }), quiet, false},
	} {
		if got := announces(tc.c, rules(tc.alert)); got != tc.want {
			t.Errorf("%s: announces = %v, want %v", what, got, tc.want)
		}
	}
	r := rules(quiet)
	r.blocked = func(author string) bool { return author == "them" }
	if announces(one(nil), r) {
		t.Error("a blocked member of a group is announced")
	}
}

func TestBlockedAuthorsAreFoundByTheirNode(t *testing.T) {
	nodeOf := func(peer string) (string, bool) {
		n, ok := map[string]string{"peer-a": "node-a", "peer-b": "node-b"}[peer]
		return n, ok
	}
	blocked := blockedAuthors(func() ([]app.Contact, error) {
		return []app.Contact{{Node: "node-a", Blocked: true}, {Node: "node-b"}}, nil
	}, nodeOf)
	for peer, want := range map[string]bool{"peer-a": true, "peer-b": false, "unknown": false, "": false} {
		if got := blocked(peer); got != want {
			t.Errorf("blocked(%q) = %v", peer, got)
		}
	}
}

// A stranger's request has a signal of its own, which the app shows quietly. A chat the user has
// answered is an ordinary one, contact or not.
func TestAStrangersRequestHasItsOwnSignal(t *testing.T) {
	if newRequestEvent != `{"kind":"message.request","source":"chat"}` {
		t.Fatalf("the event is %q", newRequestEvent)
	}
	quiet := func(convlog.Message) string { return app.AlertQuiet }
	one := func(edit func(*app.ConvChange)) app.ConvChange {
		c := change([]string{"1"}, convlog.Message{ID: "1", Text: "hi", Kind: "text", Author: "them"})
		c.Conversation.Request, c.Conversation.Asks = true, true
		if edit != nil {
			edit(&c)
		}
		return c
	}
	for what, tc := range map[string]struct {
		c    app.ConvChange
		want string
	}{
		"a request":                  {one(nil), newRequestEvent},
		"answered, still no contact": {one(func(c *app.ConvChange) { c.Conversation.Asks = false }), newMessageEvent},
		"a contact":                  {one(func(c *app.ConvChange) { c.Conversation.Request, c.Conversation.Asks = false, false }), newMessageEvent},
		"a blocked stranger":         {one(func(c *app.ConvChange) { c.Conversation.Blocked = true }), ""},
		"an old request":             {one(func(c *app.ConvChange) { c.Messages[0].TS = time.Now().Add(-30 * 24 * time.Hour).UnixMilli() }), ""},
		"a request already read":     {one(func(c *app.ConvChange) { c.Conversation.Unread = 0 }), ""},
		"my own line in such a chat": {one(func(c *app.ConvChange) { c.Messages[0].Mine = true }), ""},
		"an edit of what was asked":  {one(func(c *app.ConvChange) { c.Fresh = nil }), ""},
	} {
		if got := signalOf(tc.c, rules(quiet)); got != tc.want {
			t.Errorf("%s: signal %q, want %q", what, got, tc.want)
		}
	}
	r := rules(quiet)
	r.blocked = func(string) bool { return true }
	if got := signalOf(one(nil), r); got != "" {
		t.Errorf("a blocked author: %q", got)
	}
}
