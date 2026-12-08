package chat

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Which ways a message of chat/2 takes, and in which order: the table the delivery is held to while
// it is taken apart. "open" is a send over a session there is, "call" one that makes the session,
// "box" a deposit by account, "queue N" one into a named queue.

type tape struct {
	mu  sync.Mutex
	log []string
}

func (t *tape) add(s string) { t.mu.Lock(); t.log = append(t.log, s); t.mu.Unlock() }

// check takes what was recorded and holds it to want: "a > b+c" is a, then b and c in either order;
// "x ~ a > b" is a then b, with one x anywhere among them but before a call (x runs beside them).
func (t *tape) check(tb testing.TB, step, want string) {
	tb.Helper()
	t.mu.Lock()
	got := t.log
	t.log = nil
	t.mu.Unlock()
	seen := slices.Clone(got)
	if beside, then, ok := strings.Cut(want, " ~ "); ok {
		i := slices.Index(seen, beside)
		if c := slices.Index(seen, "call"); i < 0 || c >= 0 && c < i {
			tb.Fatalf("%s: went %v, want %q", step, got, want)
		}
		seen, want = slices.Delete(seen, i, i+1), then
	}
	var groups []string
	if want != "" {
		groups = strings.Split(want, " > ")
	}
	rest := seen
	for _, g := range groups {
		ways := strings.Split(g, "+")
		slices.Sort(ways)
		n := min(len(ways), len(rest))
		have := slices.Clone(rest[:n])
		slices.Sort(have)
		if !slices.Equal(have, ways) {
			tb.Fatalf("%s: went %v, want %q", step, got, want)
		}
		rest = rest[n:]
	}
	if len(rest) != 0 {
		tb.Fatalf("%s: went %v, want %q", step, got, want)
	}
}

type tapedLink struct {
	*ways
	t *tape
}

func (l tapedLink) DeliverOpen(ctx context.Context, device [32]byte, env []byte) (uint32, error) {
	l.t.add("open")
	return l.ways.DeliverOpen(ctx, device, env)
}

func (l tapedLink) Deliver(ctx context.Context, device [32]byte, env []byte) (uint32, error) {
	l.t.add("call")
	return l.ways.Deliver(ctx, device, env)
}

type tapedMail struct {
	mailFake
	t *tape
}

func (m tapedMail) Deposit(ctx context.Context, node [32]byte, env []byte) error {
	m.t.add("box")
	return m.mailFake.Deposit(ctx, node, env)
}

type tapedQueues struct {
	*anchors
	t *tape
}

func (m tapedQueues) DepositTo(ctx context.Context, to MailTarget, env []byte) error {
	m.t.add("queue " + strconv.Itoa(int(to.Queue[0])))
	return m.anchors.DepositTo(ctx, to, env)
}

// rig is a, whose ways are recorded, and b.
type rig struct {
	t    *testing.T
	w    *world
	a, b *peer
	l    *ways
	m    *anchors // the named queues, when a deposits into them
	tape *tape
}

func newRig(t *testing.T, queues bool) *rig {
	t.Helper()
	r := &rig{t: t, w: newWorld(t), tape: &tape{},
		l: &ways{open: map[[32]byte]bool{}, hang: map[[32]byte]chan struct{}{}, gate: map[[32]byte]chan struct{}{}}}
	r.w.tune = func(sc *ServiceConfig) {
		r.l.linkFake = *sc.Link.(*linkFake)
		sc.Link = tapedLink{r.l, r.tape}
		sc.Mail = tapedMail{mailFake{w: r.w}, r.tape}
		if queues {
			r.m = &anchors{mailFake: mailFake{w: r.w}, refuse: map[byte]error{}, put: map[byte][][]byte{},
				book: PeerAddresses{Private: []MailTarget{queue(1), queue(2)}, Recovery: []MailTarget{queue(9)}}}
			q := tapedQueues{r.m, r.tape}
			sc.Mail, sc.Addresses, sc.Reach = q, r.m, r.m
		}
	}
	r.a = r.w.newPeer()
	r.w.tune = nil
	r.b = r.w.newPeer()
	return r
}

func (r *rig) session(on bool) {
	r.l.mu.Lock()
	r.l.open[r.b.self.Device] = on
	r.l.mu.Unlock()
}

func (r *rig) unreachable() {
	r.w.mu.Lock()
	r.w.down[r.b.self.Device] = true
	r.w.mu.Unlock()
}

// talked: the chat session is there, so that what follows starts none.
func (r *rig) talked() {
	r.t.Helper()
	if r.m != nil {
		r.m.set(func() { r.m.refuse[1], r.m.refuse[2] = ErrQueueFull, ErrQueueFull })
		defer r.m.set(func() { delete(r.m.refuse, 1); delete(r.m.refuse, 2) })
	}
	established(r.t, r.w, r.a, r.b, r.l)
	r.a.svc.Wait()
	r.session(false)
	r.tape.mu.Lock()
	r.tape.log = nil
	r.tape.mu.Unlock()
}

func (r *rig) letter() [16]byte { r.t.Helper(); return r.w.send(r.a, r.b, "a letter") }

func (r *rig) sync(size int) [16]byte {
	r.t.Helper()
	id, err := r.a.svc.Send(context.Background(), r.b.self.Node,
		&chatpb.PersonalMessageProto{Timestamp: 1_800_000_000, ConvSync: bytes.Repeat([]byte{7}, size)})
	if err != nil {
		r.t.Fatal(err)
	}
	return id
}

// after moves the clock, runs a pass to its end and holds what was sent to want.
func (r *rig) after(d time.Duration, step, want string) {
	r.t.Helper()
	r.w.clock.Add(d)
	r.w.pass(r.a, 10*time.Second)
	r.a.svc.Wait()
	r.tape.check(r.t, step, want)
}

func (r *rig) is(id [16]byte, want State) {
	r.t.Helper()
	if got := status(r.a, id); got != want {
		r.t.Fatalf("state %v, want %v", got, want)
	}
}

type cards struct {
	res    *dht.Resolved
	queues []MailTarget
}

func (c cards) Peer([32]byte) (*dht.Resolved, []MailTarget, bool) { return c.res, c.queues, true }
func (c cards) Writer([32]byte, []byte) (*dht.Resolved, bool)     { return nil, false }
func (c cards) Lost([32]byte)                                     {}

func TestTheWaysOfAMessageAndTheirOrder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queues bool
		run    func(r *rig)
	}{
		{"a letter over a session lies in the mailbox too", false, func(r *rig) {
			r.talked()
			r.session(true)
			id := r.letter()
			r.after(0, "first pass", "open+box")
			r.is(id, StateDelivered)
		}},
		{"a sync over a session spends no mailbox", false, func(r *rig) {
			r.talked()
			r.session(true)
			id := r.sync(100)
			r.after(0, "first pass", "open")
			r.is(id, StateDelivered)
		}},
		{"a sync over a broken session goes to the mailbox after it", false, func(r *rig) {
			r.talked()
			r.session(true)
			r.l.broken = true
			id := r.sync(100)
			r.after(0, "first pass", "open > box")
			r.is(id, StateMailbox)
		}},
		{"a sync over a silent session goes to the mailbox beside it", false, func(r *rig) {
			r.talked()
			r.session(true)
			hang := make(chan struct{})
			r.l.hang[r.b.self.Device] = hang
			id := r.sync(100)
			r.w.pass(r.a, 10*time.Second) // comes back on the deposit; the send over the session still hangs
			r.tape.check(r.t, "hedge", "open > box")
			r.is(id, StateMailbox)
			close(hang)
			r.a.svc.Wait()
			r.tape.check(r.t, "the late answer", "")
			r.is(id, StateDelivered)
		}},
		{"a large sync does not race: the call, and the mailbox when it fails", false, func(r *rig) {
			r.talked()
			r.session(true)
			id := r.sync(raceMax + 1)
			r.after(0, "reachable", "call")
			r.is(id, StateDelivered)
			r.unreachable()
			id = r.sync(raceMax + 1)
			r.after(0, "unreachable", "call > box")
			r.is(id, StateMailbox)
		}},
		{"no session: the mailbox, and a call when no receipt came", false, func(r *rig) {
			r.talked()
			id := r.letter()
			r.after(0, "first pass", "open+box")
			r.is(id, StateMailbox)
			r.after(CallAfter-time.Second, "before CallAfter", "")
			r.after(time.Second, "at CallAfter", "call")
			r.is(id, StateDelivered)
		}},
		{"the mailbox refuses: the call at once", false, func(r *rig) {
			r.talked()
			r.w.mailDown = true
			id := r.letter()
			r.after(0, "first pass", "open+box > call")
			r.is(id, StateDelivered)
		}},
		{"nothing takes it: it waits", false, func(r *rig) {
			r.talked()
			r.w.mailDown = true
			r.unreachable()
			id := r.letter()
			r.after(0, "first pass", "open+box > call")
			r.is(id, StateWaiting)
		}},
		{"what follows the first letter of a session goes where it lies", false, func(r *rig) {
			one := r.letter()
			r.after(0, "the first", "open+box")
			r.is(one, StateMailbox)
			r.session(true)
			two := r.letter()
			r.after(0, "the second, with a session by now", "box")
			r.is(two, StateMailbox)
		}},
		{"what follows a first letter that is nowhere waits for it", false, func(r *rig) {
			r.w.mailDown = true
			r.unreachable()
			one := r.letter()
			r.after(0, "the first", "open+box > call")
			r.is(one, StateWaiting)
			two := r.letter()
			r.after(0, "the second", "")
			r.is(two, StateWaiting)
		}},
		{"a way to the contact makes a boxed letter call at once", false, func(r *rig) {
			r.talked()
			r.unreachable()
			id := r.letter()
			r.after(0, "first pass", "open+box")
			r.after(time.Second, "nothing is due", "")
			node := r.b.self.Node
			r.a.svc.RetryNow(&node)
			r.after(0, "woken", "call")
			r.is(id, StateMailbox)
		}},
		{"a way to the contact makes a waiting letter due at once", false, func(r *rig) {
			r.talked()
			r.w.mailDown = true
			r.unreachable()
			id := r.letter()
			r.after(0, "first pass", "open+box > call")
			r.after(0, "paused", "")
			node := r.b.self.Node
			r.a.svc.RetryNow(&node)
			r.after(0, "woken", "open+box > call")
			r.is(id, StateWaiting)
		}},
		{"named queues: the first anchor, the second only when it refuses", true, func(r *rig) {
			r.talked()
			r.unreachable()
			id := r.letter()
			r.after(0, "first pass", "open+queue 1")
			r.is(id, StateMailbox)
			r.m.set(func() { r.m.refuse[1] = errors.New("refused") })
			other := r.letter()
			r.after(0, "the first anchor refuses", "open ~ queue 1 > queue 2")
			r.is(other, StateMailbox)
		}},
		{"queues that are gone: the recovery queue is asked", true, func(r *rig) {
			r.talked()
			r.unreachable()
			r.m.set(func() { r.m.refuse[1], r.m.refuse[2] = ErrNoQueue, ErrNoQueue })
			id := r.letter()
			r.after(0, "first pass", "open ~ queue 1 > queue 2 > call")
			r.is(id, StateStale)
			r.after(time.Minute, "the request for an address", "open ~ queue 9 > call")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(newRig(t, tc.queues))
		})
	}
}

// A copy for another device of the account: over a session, else into the queue of its card; never
// to the mailbox of the account.
func TestTheWaysOfACopyForAnOwnDevice(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cards bool
		open  bool
		want  string
		state int // items left in the outbox
	}{
		{"over a session", true, true, "open", 0},
		{"without a session into the queue of the card", true, false, "open > queue 5", 0},
		{"without cards the call only", false, false, "call", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, true)
			a2 := r.w.newSibling(r.a)
			if tc.cards {
				r.a.svc.cfg.OwnPeers = cards{
					res:    &dht.Resolved{Devices: r.a.dl, Prekeys: []*objects.Prekeys{a2.prekeys()}},
					queues: []MailTarget{queue(5)},
				}
			}
			r.l.open[a2.self.Device] = tc.open
			r.w.down[a2.self.Device] = !tc.cards
			if n := r.a.svc.SendOwn(ownCopy("mine"), time.Hour); n != 1 {
				t.Fatalf("%d devices queued", n)
			}
			r.after(0, tc.name, tc.want)
			if n := r.a.svc.Stats().Outbox; n != tc.state {
				t.Fatalf("%d left in the outbox, want %d", n, tc.state)
			}
		})
	}
}
