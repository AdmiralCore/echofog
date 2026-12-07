package node_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// journalPair is a session from a to b whose client keeps its journal.
func journalPair(t *testing.T) (a, b *testNode, s *mux.Session, journal *lockedBuffer) {
	t.Helper()
	qb := newCarrierQueue()
	b = newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qb}, nil, nil)
	journal = &lockedBuffer{}
	journalSoFar := journal
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("journal of a:\n%s", journalSoFar.String())
		}
	})
	a = newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) {
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	p := memcarrier.NewQUIC()
	qb.push(p.Server)
	_, s, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: p.Client})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	waitFor(t, 10*time.Second, "b holds the session", func() bool { return len(node.TableSessions(b.rt)) == 1 })
	return a, b, s, journal
}

func journalLine(t *testing.T, journal *lockedBuffer, msg string) string {
	t.Helper()
	var found string
	waitFor(t, 10*time.Second, "the journal says "+msg, func() bool {
		for _, line := range strings.Split(journal.String(), "\n") {
			if strings.Contains(line, `msg="`+msg+`"`) {
				found = line
				return true
			}
		}
		return false
	})
	return found
}

func wantAttrs(t *testing.T, line string, attrs ...string) {
	t.Helper()
	for _, a := range attrs {
		if !strings.Contains(line+" ", " "+a) {
			t.Fatalf("want %q in: %s", a, line)
		}
	}
}

// The journal says that a session ended, why and who ended it, under a local number: a GOAWAY of
// the peer, whose free text never reaches the journal.
func TestJournalSaysThePeerEndedTheSession(t *testing.T) {
	t.Parallel()
	_, b, s, journal := journalPair(t)
	wantAttrs(t, journalLine(t, journal, "node: session open"), "session=1 ")
	// The frame alone: Session.GoAway of a session without streams also closes the carrier at once,
	// and over this carrier the close may be seen before the frame is read.
	bye := frame.GoAway{Code: frame.CodeGoingAway, Reason: "SECRET 203.0.113.7"}
	if err := node.TableSessions(b.rt)[0].Session.SendControl(frame.TypeGoAway, 0, bye.Append(nil)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the session ends", func() bool {
		select {
		case <-s.Done():
			return true
		default:
			return false
		}
	})
	line := journalLine(t, journal, "node: session closed")
	wantAttrs(t, line, "session=1 ", "class=goaway ", "by=peer ", "code=8 ", "seconds=")
	all := journal.String()
	for _, secret := range []string{"SECRET", "203.0.113", "127.0.0.1", b.id.DeviceID.String()} {
		if strings.Contains(all, secret) {
			t.Fatalf("the journal carries %q: %s", secret, all)
		}
	}
}

// A lost path has its own line with its class, and the end of the session repeats it.
func TestJournalSaysAPathWasLost(t *testing.T) {
	t.Parallel()
	_, b, s, journal := journalPair(t)
	_ = node.TableSessions(b.rt)[0].Session.Close()
	wantAttrs(t, journalLine(t, journal, "node: session path lost"), "session=1 ", "path=", "by=")
	_ = s.Close()
	line := journalLine(t, journal, "node: session closed")
	wantAttrs(t, line, "session=1 ", "class=closed ", "by=local ", "last_path=")
	if strings.Contains(journal.String(), b.id.DeviceID.String()) {
		t.Fatalf("the journal names the device: %s", journal.String())
	}
}

// A path that stops answering (keepalive) has a line too, and a session the repair gives up says
// that the repair closed it: otherwise it reads as an unexplained local close.
func TestJournalSaysTheRepairClosedASessionThatStoppedAnswering(t *testing.T) {
	t.Parallel()
	a, _, s, journal := journalPair(t)
	node.TriggerPathFailing(a.rt, s)
	wantAttrs(t, journalLine(t, journal, "node: session path failing"), "session=1 ")
	line := journalLine(t, journal, "node: session closed")
	wantAttrs(t, line, "session=1 ", "class=closed ", "by=local ", "closer=repair")
}

// The threshold of a session of the node reaches the journal: its path falls silent, and the line
// with RTT and threshold appears.
func TestJournalSaysAPathOfASessionFellQuiet(t *testing.T) {
	t.Parallel()
	qb := newCarrierQueue()
	b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{qb}, nil, nil)
	journal := &lockedBuffer{}
	a := newTestNodeWith(t, cards.Visible, false, nil, nil, func(c *node.Config) {
		c.Log = slog.New(slog.NewTextHandler(journal, &slog.HandlerOptions{Level: slog.LevelInfo}))
	})
	b.start(t)
	a.start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	p := memcarrier.NewQUIC()
	qb.push(p.Server)
	_, s, err := a.rt.Session(ctx, b.id.DeviceID, node.DialOpt{Card: b.peerCard(t), Carrier: p.Client})
	if err != nil {
		t.Fatalf("session: %v", err)
	}
	journalLine(t, journal, "node: session open")
	p.SetLatency(time.Hour) // nothing crosses any more, and nothing says the carrier is broken
	// A PING that is not answered is what the path is judged by. It is sent here: the keepalive one
	// comes after a random wait of up to 24 s, and on a loaded machine that left too little time.
	pinged := make(chan struct{})
	go func() {
		defer close(pinged)
		_, _ = s.Ping(ctx)
	}()
	defer func() { cancel(); <-pinged }()
	waitFor(t, 45*time.Second, "the journal says the path is quiet", func() bool {
		return strings.Contains(journal.String(), `msg="node: session path quiet"`)
	})
	wantAttrs(t, journalLine(t, journal, "node: session path quiet"), "session=1 ", "trigger=", "rtt_ms=", "threshold_ms=")
}
