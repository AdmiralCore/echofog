package node_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

type lockedJournal struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (j *lockedJournal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.Write(p)
}

func (j *lockedJournal) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.String()
}

var journalWord = regexp.MustCompile(`(state|reason)=([a-z-]+)`)

// tally counts the delivery lines of a journal by state and reason.
func (j *lockedJournal) tally() string {
	n := map[string]int{}
	for _, line := range strings.Split(j.String(), "\n") {
		if !strings.Contains(line, `msg="delivery: out"`) {
			continue
		}
		var key []string
		for _, m := range journalWord.FindAllString(line, -1) {
			key = append(key, m)
		}
		n[strings.Join(key, " ")]++
	}
	var out []string
	for k, v := range n {
		out = append(out, fmt.Sprintf("%6d %s", v, k))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// loadClient is entryClient with a journal and a count of the letters that came in.
func loadClient(t *testing.T, w *mailboxWorld, j *lockedJournal) *mailNode {
	t.Helper()
	n := &mailNode{}
	var rt *node.Runtime
	var mu sync.Mutex
	n.testNode = newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.NoVolunteerAnchors = true
		c.MailboxRelays = func() [][32]byte {
			mu.Lock()
			defer mu.Unlock()
			return v2api.MailboxRelays(rt)
		}
		if j != nil {
			c.Log = slog.New(slog.NewTextHandler(j, &slog.HandlerOptions{Level: slog.LevelInfo}))
		}
		c.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.texts = append(n.texts, in.Message.GetText())
			return nil
		}}
	})
	mu.Lock()
	rt = n.testNode.rt
	mu.Unlock()
	n.start(t)
	for _, a := range []*testNode{w.f, w.m} {
		joinEntry(t, w, n.rt, a)
	}
	knows(t, n, w)
	return n
}

func (n *mailNode) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.texts)
}

func relayLine(w *mailboxWorld) string {
	var out []string
	for i, a := range []*testNode{w.f, w.m} {
		s := a.rt.RelayStats()
		out = append(out, fmt.Sprintf("anchor%d connects=%d circuits=%d refused=%d limit=%d", i+1,
			s.Connects.Load(), s.Circuits.Load(), s.Refused.Load(), s.LimitRefused.Load()))
	}
	return strings.Join(out, "; ")
}

// A measurement, not a check: an anchor pair, one addressee and many senders in one process (G6).
// EF_ANCHOR_LOAD=senders[,letters back to each].
func TestAnchorLoadMeasure(t *testing.T) {
	spec := os.Getenv("EF_ANCHOR_LOAD")
	if spec == "" {
		t.Skip("set EF_ANCHOR_LOAD")
	}
	first, second, _ := strings.Cut(spec, ",")
	senders, _ := strconv.Atoi(first)
	back, _ := strconv.Atoi(second)
	w := newEntryWorld(t)
	j := &lockedJournal{}
	began := time.Now()
	a := loadClient(t, w, j)
	var all []*mailNode
	for range senders {
		all = append(all, loadClient(t, w, nil))
	}
	aIn := a.intro(t)
	var intros []*chatpb.Intro
	for _, s := range all {
		intros = append(intros, s.intro(t))
		if err := node.OfferIntro(s.rt, [32]byte(a.id.NodeID), aIn); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("set up %d senders in %v", senders, time.Since(began).Round(time.Millisecond))

	send := func(from *mailNode, to *mailNode, text string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := from.rt.Chat().Send(ctx, [32]byte(to.id.NodeID), &chatpb.PersonalMessageProto{Text: text}); err != nil {
			t.Error(err)
		}
	}
	wait := func(what string, d time.Duration, done func() (int, int)) {
		start := time.Now()
		for {
			have, want := done()
			if have >= want || time.Since(start) > d {
				t.Logf("%s: %d of %d in %v; %s", what, have, want, time.Since(start).Round(100*time.Millisecond), relayLine(w))
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	// every sender writes to A at once
	for i, s := range all {
		go send(s, a, fmt.Sprint("hello ", i))
	}
	wait("letters to A", 90*time.Second, func() (int, int) { return a.count(), senders })

	// every sender holds a session with A, as a member of its space does
	var mu sync.Mutex
	ok, errs := 0, map[string]int{}
	var wg sync.WaitGroup
	start := time.Now()
	for _, s := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _, err := s.rt.Session(ctx, node.DeviceID(a.id.DeviceID), node.DialOpt{})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs[err.Error()]++
				return
			}
			ok++
		}()
	}
	wg.Wait()
	t.Logf("sessions with A: %d of %d in %v; %s", ok, senders, time.Since(start).Round(100*time.Millisecond), relayLine(w))
	for e, n := range errs {
		t.Logf("  %d: %s", n, e)
	}

	// A answers every sender with the history of the space
	if back > 0 {
		for i, s := range all {
			if err := node.OfferIntro(a.rt, [32]byte(s.id.NodeID), intros[i]); err != nil {
				t.Fatal(err)
			}
		}
		for i, s := range all {
			go func() {
				for k := range back {
					send(a, s, fmt.Sprint("history ", i, " ", k))
				}
			}()
		}
		wait("history from A", 120*time.Second, func() (int, int) {
			n := 0
			for _, s := range all {
				n += s.count()
			}
			return n, senders * back
		})
		time.Sleep(25 * time.Second) // the deposits still on their way end
		t.Logf("after 25 s more; %s", relayLine(w))
	}
	t.Logf("journal of A:\n%s", j.tally())
	slow := 0
	for _, line := range strings.Split(j.String(), "\n") {
		if strings.Contains(line, "limit") && slow < 5 {
			slow++
			t.Log(line)
		}
	}
}
