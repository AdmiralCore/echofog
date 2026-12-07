package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/frame"
)

// A session takes DeliverRate DELIVER frames a second and closes the rest unanswered (services.md 4.4). A sender with
// more than that to say, a space's history handed to a newcomer, keeps under the rate itself: a letter turned away
// waits for seconds while later ones move the ratchet on, and may not open when it comes at last.

// answering is a link to a device that takes every letter, and the streams opened on it.
func answering(t *testing.T) (*StreamLink, *[]*replyStream) {
	var streams []*replyStream
	l := &StreamLink{Open: func(context.Context, [32]byte) (Stream, error) {
		rs := &replyStream{fakeStream: newStream()}
		rs.reply = func(req uint64) []frame.Frame { return []frame.Frame{delivered(t, req, chatpb.StatusOK)} }
		streams = append(streams, rs)
		return rs, nil
	}}
	return l, &streams
}

func letters(t *testing.T, l *StreamLink, ctx context.Context, device byte, n int) {
	t.Helper()
	for range n {
		if st, err := l.Deliver(ctx, [32]byte{device}, []byte("e")); err != nil || st != chatpb.StatusOK {
			t.Fatalf("%d %v", st, err)
		}
	}
}

func TestNoMoreLettersASecondThanASessionTakes(t *testing.T) {
	t.Parallel()
	l, _ := answering(t)
	var at []time.Time
	for range 2 * DeliverRate {
		letters(t, l, context.Background(), 1, 1)
		at = append(at, time.Now())
	}
	for i := range at {
		if j := i + DeliverRate - 1; j < len(at) && at[j].Sub(at[i]) < time.Second {
			t.Fatalf("letters %d to %d, %d of them, within %v", i, j, DeliverRate, at[j].Sub(at[i]))
		}
	}
	if d := at[len(at)-1].Sub(at[0]); d > 4*time.Second {
		t.Fatalf("%d letters took %v", len(at), d)
	}
}

// What a call says now does not wait behind a history, and another device has its own count.
func TestAnUrgentLetterAndAnotherDeviceDoNotWait(t *testing.T) {
	t.Parallel()
	l, _ := answering(t)
	letters(t, l, context.Background(), 1, DeliverRate*4/5)
	start := time.Now()
	letters(t, l, urgent(context.Background()), 1, 1)
	letters(t, l, context.Background(), 2, 1)
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("waited %v", d)
	}
}

// A letter that has no time to wait for its turn is not sent: nothing was tried.
func TestALetterWithNoTimeForItsTurnIsNotSent(t *testing.T) {
	t.Parallel()
	l, streams := answering(t)
	letters(t, l, context.Background(), 1, DeliverRate*4/5)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := l.Deliver(ctx, [32]byte{1}, []byte("e")); !errors.Is(err, ErrNotConnected) {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 80*time.Millisecond || len(*streams) != DeliverRate*4/5 {
		t.Fatalf("after %v, %d streams", d, len(*streams))
	}
}

// A device there is no way to takes no turns.
func TestAStreamThatDoesNotOpenTakesNoTurn(t *testing.T) {
	t.Parallel()
	l := &StreamLink{Open: func(context.Context, [32]byte) (Stream, error) { return nil, errors.New("no path") }}
	start := time.Now()
	for range 2 * DeliverRate {
		if _, err := l.Deliver(context.Background(), [32]byte{1}, []byte("e")); err == nil {
			t.Fatal("no path was not an error")
		}
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("waited %v", d)
	}
}

// A letter given up while it waits gives its turn back.
func TestALetterGivenUpWhileItWaitsTakesNoTurn(t *testing.T) {
	t.Parallel()
	l, streams := answering(t)
	letters(t, l, context.Background(), 1, DeliverRate*4/5)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := l.Deliver(ctx, [32]byte{1}, []byte("e")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	l.pace.mu.Lock()
	defer l.pace.mu.Unlock()
	if n := len(l.pace.devices[[32]byte{1}].turns); n != DeliverRate*4/5 || len(*streams) != n {
		t.Fatalf("%d turns taken, %d streams", n, len(*streams))
	}
}

// The service marks what a window says now, as it does a call.
func TestAWindowsWordIsSentAsUrgent(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	before := l.urgentSends()
	if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, Metadata: "fogcall2:{}"}); err != nil {
		t.Fatal(err)
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if n := l.urgentSends() - before; n != 1 {
		t.Fatalf("%d urgent sends, want the word", n)
	}
}

// The service marks what a call says, and not a letter.
func TestACallIsSentAsUrgent(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	w.send(a, b, "a letter")
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if n := l.urgentSends(); n != 0 {
		t.Fatalf("%d urgent sends of letters", n)
	}
	if _, err := a.svc.SendCall(b.self.Node, invite("call_now")); err != nil {
		t.Fatal(err)
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if n := l.urgentSends(); n != 1 {
		t.Fatalf("%d urgent sends, want the call", n)
	}
}

// The wire of another service, a forward, an album or a voice note among them, waits its turn as a letter does.
func TestAWireWordWaitsItsTurn(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	n := len(l.marked(0))
	if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, Metadata: "album"}); err != nil {
		t.Fatal(err)
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if m := l.marked(n); m != "l" || l.urgentSends() != 0 {
		t.Fatalf("marks %q, %d urgent", m, l.urgentSends())
	}
}

// What is queued for a space and what compares conversations are pages; the letters of the account go before them in a
// pass, three before each page.
func TestInAPassTheLettersGoBeforeThePages(t *testing.T) {
	for name, send := range map[string]func(*Service, [32]byte, *chatpb.PersonalMessageProto) error{
		"news of a space": func(s *Service, to [32]byte, m *chatpb.PersonalMessageProto) error {
			m.ConvEvent = []byte("page")
			_, err := s.SendSpace(context.Background(), to, m)
			return err
		},
		"syncs": func(s *Service, to [32]byte, m *chatpb.PersonalMessageProto) error {
			m.ConvSync = []byte("page")
			_, err := s.Send(context.Background(), to, m)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, a, b, l := racing(t)
			established(t, w, a, b, l)
			n := len(l.marked(0))
			for range 3 {
				if err := send(a.svc, b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000}); err != nil {
					t.Fatal(err)
				}
			}
			for range 4 {
				w.send(a, b, "a letter")
			}
			w.pass(a, 10*time.Second)
			a.svc.Wait()
			if m := l.marked(n); m != "lllplpp" {
				t.Fatalf("sent %q", m)
			}
		})
	}
}

// News of a space that no open session takes is a page on the ordinary way too.
func TestNewsOnTheOrdinaryWayIsStillAPage(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	l.open[b.self.Device] = false
	w.mailDown = true
	n := len(l.marked(0))
	if _, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, ConvEvent: []byte("news")}); err != nil {
		t.Fatal(err)
	}
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	if m := l.marked(n); m != "p" {
		t.Fatalf("marks %q", m)
	}
}

// A receipt is no letter of a person: it keeps its place behind the news, while the letter queued after it goes ahead.
func TestAReceiptIsNotTakenAheadOfNews(t *testing.T) {
	w, a, b, l := racing(t)
	established(t, w, a, b, l)
	n := len(l.marked(0))
	if _, err := a.svc.SendSpace(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, ConvEvent: []byte("news")}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Send(context.Background(), b.self.Node, &chatpb.PersonalMessageProto{Timestamp: 1_800_000_000,
		Control: &chatpb.Control{Kind: &chatpb.Control_Delivered{Delivered: &chatpb.Receipt{Ids: [][]byte{make([]byte, 16)}}}}}); err != nil {
		t.Fatal(err)
	}
	w.send(a, b, "a letter")
	w.pass(a, 10*time.Second)
	a.svc.Wait()
	// the letter, the news, then the receipt
	if m := l.marked(n); m != "lpl" {
		t.Fatalf("sent %q", m)
	}
}
