package mobile

import (
	"context"
	"errors"
	"slices"
	"strings"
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

func change(fresh []string, msgs ...convlog.Message) app.ConvChange {
	return app.ConvChange{Ref: app.ChatRef{Kind: "dm", ID: "x"}, Messages: msgs, Fresh: fresh, Rev: 1}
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
		if got := announces(tc.c, loud); got != tc.want {
			t.Errorf("%s: announces = %v, want %v", what, got, tc.want)
		}
	}
}

// A chat change reaches the app as it did, followed by the signal when it brings a message to announce.
// Neither carries the message.
func TestAChatChangeEmitsTheSignal(t *testing.T) {
	cb := newAppCallbacks()
	startApp(t, t.TempDir(), cb, &xorStore{}, "")
	defer Stop()
	quiet := func(convlog.Message) string { return app.AlertQuiet }
	cur.onChat(change([]string{"1"}, convlog.Message{ID: "1", Text: "my secret", Kind: "text", Mine: true}), quiet)
	cur.onChat(change([]string{"2"}, convlog.Message{ID: "2", Text: "their secret", Kind: "text"}), quiet)
	waitEvent(t, cb, "message.new")
	cb.mu.Lock()
	defer cb.mu.Unlock()
	signals := 0
	for _, e := range cb.events {
		if e == newMessageEvent {
			signals++
		}
		if strings.Contains(e, "secret") {
			t.Errorf("an event carries a message: %s", e)
		}
	}
	if signals != 1 {
		t.Fatalf("%d signals for one message of another and one of mine; events %v", signals, cb.events)
	}
}

// fetches replaces the fetch of the core for one test and records the state each fetch ran in.
func fetches(t *testing.T, during func()) *[]node.Background {
	t.Helper()
	seen := &[]node.Background{}
	old := fetchMailbox
	fetchMailbox = func(ctx context.Context, rt *node.Runtime) error {
		*seen = append(*seen, rt.Background())
		if _, ok := ctx.Deadline(); !ok {
			return errors.New("a fetch without a time limit")
		}
		if during != nil {
			during()
		}
		return nil
	}
	t.Cleanup(func() { fetchMailbox = old })
	return seen
}

// A scheduled job: a suspended node may dial for the fetch, and is suspended again afterwards.
func TestFetchOnceLiftsASuspendedNodeForTheFetch(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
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
}

// What the app says while a fetch runs wins: the window may open in the middle of a job.
func TestAStateSetDuringAFetchStays(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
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
}

// Two fetches at once: the node is suspended again only when the last one is over.
func TestOverlappingFetchesKeepTheNodeAwake(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	if err := Background("suspended"); err != nil {
		t.Fatal(err)
	}
	entered, gate := make(chan struct{}, 2), make(chan struct{})
	old := fetchMailbox
	fetchMailbox = func(_ context.Context, rt *node.Runtime) error {
		entered <- struct{}{}
		<-gate
		return nil
	}
	defer func() { fetchMailbox = old }()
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
	close(gate)
	within(t, done, "the second fetch")
	if got := cur.rt.Background(); got != node.BackgroundSuspended {
		t.Fatalf("after both: %q", got)
	}
}

func TestFetchOnceReportsFailureAndTheLimit(t *testing.T) {
	if err := FetchOnce(5); !errors.Is(err, errNotStarted) {
		t.Fatalf("before Start: %v", err)
	}
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	old := fetchMailbox
	defer func() { fetchMailbox = old }()
	var left []time.Duration
	fetchMailbox = func(ctx context.Context, _ *node.Runtime) error {
		end, _ := ctx.Deadline()
		left = append(left, time.Until(end).Round(time.Second))
		return errors.New("no relay")
	}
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
}

// After a change of network the fetch loop may be in a long pause that failures of the old one made.
func TestNetworkChangedWakesTheMailbox(t *testing.T) {
	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer Stop()
	woken := 0
	old := wakeMailbox
	wakeMailbox = func(*node.Runtime) { woken++ }
	defer func() { wakeMailbox = old }()
	if err := NetworkChanged(); err != nil {
		t.Fatal(err)
	}
	if woken != 1 {
		t.Fatalf("the mailbox was woken %d times", woken)
	}
}
