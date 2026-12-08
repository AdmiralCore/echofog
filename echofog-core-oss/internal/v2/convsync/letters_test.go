package convsync

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/awnumar/memguard"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// A space whose members hold no session with each other: everything goes through their space queues.

type boxed struct {
	to     int
	blob   []byte
	stored time.Time
}

type mailWorld struct {
	t     *testing.T
	mu    sync.Mutex
	now   time.Time
	queue map[[16]byte]int // queue ID -> member
	mail  []boxed
	// sent counts the letters deposited, direct the messages given to chat; lose drops a letter
	sent, direct int
	lose         func(to int, m *chatpb.PersonalMessageProto) bool
	live         bool
	// needCard: a letter leaves only when the card of the anchor is at hand (in the address or in cardKnown), as at a
	// sender that holds no card of that anchor
	needCard  bool
	cardKnown map[[32]byte]bool
	// sessions: which members hold a session with which (from, to); nil: every one, or none, as live says. wired are the
	// messages of the log sent over a session, handed over by deliver. held: the cards of anchors each member holds.
	sessions             map[[2]int]bool
	wired                []wired
	held                 map[int]map[[32]byte][]byte
	asks, answers, takes int
	askedTo              [][32]byte // whom the questions for a card went to, in order
	outsider             []byte     // a key that is no member but that Dir knows
	// down: nothing leaves this machine; skew: how far the clock of the anchor is from ours
	down   bool
	skew   time.Duration
	timers []mailTimer
	ms     []*mailMember
	group  convlog.Conv
}

type mailTimer struct {
	at time.Time
	f  func()
}

type mailMember struct {
	i     int
	eng   *Engine
	inbox *chat.MemberInbox
	pub   [32]byte
	self  chat.MemberSelf
}

func (w *mailWorld) clock() time.Time { w.mu.Lock(); defer w.mu.Unlock(); return w.now }

func (w *mailWorld) after(d time.Duration, f func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.timers = append(w.timers, mailTimer{w.now.Add(d), f})
}

type mailPost struct {
	w    *mailWorld
	from int
}

func (p mailPost) SendMember(_ context.Context, to chat.MemberAddress, m *chatpb.PersonalMessageProto) error {
	if len(to.Queues) == 0 {
		return fmt.Errorf("no queue")
	}
	c := proto.Clone(m).(*chatpb.PersonalMessageProto)
	c.Id = "000102030405060708090a0b0c0d0e0f"
	content, err := objects.Marshal(c)
	if err != nil {
		return err
	}
	env, err := chat.SealMemberWithList(p.w.ms[p.from].self, to, content, p.w.clock())
	if err != nil {
		return err
	}
	p.w.mu.Lock()
	defer p.w.mu.Unlock()
	if p.w.down {
		return fmt.Errorf("no network")
	}
	if q := to.Queues[0]; p.w.needCard && len(q.Offered) == 0 && !p.w.cardKnown[q.Relay] {
		return fmt.Errorf("%w: no card", chat.ErrAnchorUnknown)
	}
	i, ok := p.w.queue[to.Queues[0].Queue]
	if !ok {
		return fmt.Errorf("unknown queue")
	}
	p.w.sent++
	if p.w.lose == nil || !p.w.lose(i, m) {
		p.w.mail = append(p.w.mail, boxed{i, env, p.w.now})
	}
	return nil
}

type wired struct {
	from int
	to   [32]byte
	pm   *chatpb.PersonalMessageProto
}

type mailNet struct {
	w    *mailWorld
	from int
}

func (n mailNet) Send(_ context.Context, to [32]byte, pm *chatpb.PersonalMessageProto) error {
	n.w.mu.Lock()
	defer n.w.mu.Unlock()
	n.w.direct++
	if n.w.sessions != nil {
		if s, err := convlog.DecodeSync(pm.GetConvSync()); err == nil {
			if s.GetCardAsk() != nil {
				n.w.asks++
				n.w.askedTo = append(n.w.askedTo, to)
			}
			if s.GetCardAnswer() != nil {
				n.w.answers++
			}
		}
		n.w.wired = append(n.w.wired, wired{n.from, to, pm})
	}
	return nil // no contact of the receiver: it never arrives
}

func (w *mailWorld) liveFor(i int, node [32]byte) bool {
	if w.sessions == nil {
		return w.live
	}
	for j, m := range w.ms {
		if NodeOf(m.pub) == node {
			return w.sessions[[2]int{i, j}]
		}
	}
	return false
}

type mailDir struct{ w *mailWorld }

func (d mailDir) Pub(_ context.Context, node [32]byte) ([32]byte, error) {
	if len(d.w.outsider) == 32 && NodeOf([32]byte(d.w.outsider)) == node {
		return [32]byte(d.w.outsider), nil
	}
	for _, m := range d.w.ms {
		if NodeOf(m.pub) == node {
			return m.pub, nil
		}
	}
	return [32]byte{}, fmt.Errorf("unknown")
}

// deliver hands over the letters until none is left.
func (w *mailWorld) deliver() {
	for n := 0; n < 5000; n++ {
		w.mu.Lock()
		if len(w.wired) > 0 {
			x := w.wired[0]
			w.wired = w.wired[1:]
			w.mu.Unlock()
			for _, m := range w.ms {
				if NodeOf(m.pub) == x.to && len(x.pm.GetConvSync()) > 0 {
					m.eng.onSync(context.Background(), NodeOf(w.ms[x.from].pub), x.pm.GetConvSync())
				}
			}
			continue
		}
		if len(w.mail) == 0 {
			w.mu.Unlock()
			return
		}
		b := w.mail[0]
		w.mail = w.mail[1:]
		w.mu.Unlock()
		ctx := mailbox.WithStored(context.Background(), [][]byte{b.blob}, []uint64{uint64(b.stored.Add(w.skew).Unix())})
		if mine, ack := w.ms[b.to].inbox.Take(ctx, b.blob); !mine || !ack {
			w.t.Fatalf("letter to member %d: mine %v ack %v", b.to, mine, ack)
		}
	}
	w.t.Fatal("the letters do not end")
}

// pass moves the clock by d in steps, running the timers that fall due.
func (w *mailWorld) pass(d time.Duration) {
	end := w.clock().Add(d)
	for w.clock().Before(end) {
		w.mu.Lock()
		w.now = w.now.Add(10 * time.Second)
		var due []func()
		rest := w.timers[:0]
		for _, tm := range w.timers {
			if tm.at.After(w.now) {
				rest = append(rest, tm)
			} else {
				due = append(due, tm.f)
			}
		}
		w.timers = rest
		w.mu.Unlock()
		for _, f := range due {
			f()
		}
		w.deliver()
	}
}

// newMailWorld is a space of n members; each has published where its letters go.
func newMailWorld(t *testing.T, n int) *mailWorld {
	t.Helper()
	t.Cleanup(memguard.Purge)
	w := &mailWorld{t: t, now: time.Now(), queue: map[[16]byte]int{}, group: convlog.Group("g1")}
	var tws []*identity.Throwaway
	var pubs [][32]byte
	for i := 0; i < n; i++ {
		tw, err := identity.NewThrowaway()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tw.Destroy)
		tws = append(tws, tw)
		var pub [32]byte
		copy(pub[:], tw.Account.Public().Key())
		pubs = append(pubs, pub)
	}
	founder := types.PeerPubKeyToID(types.PeerPublicKey(pubs[0]))
	k := make([]byte, 32)
	_, _ = rand.Read(k)
	sk := secret.New(k)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); _ = st.Close(); sk.Destroy() })
	for i := 0; i < n; i++ {
		i, tw := i, tws[i]
		m := &mailMember{i: i, pub: pubs[i]}
		m.self = chat.MemberSelf{Device: tw.Device,
			// a letter is signed against the real clock, whatever the clock of the test says
			Devices: func(time.Time) ([]byte, error) { return tw.DeviceList(1, time.Now()) }}
		m.eng, err = New(Config{
			Pub: m.pub, Sign: tw.Account.Sign, Store: st.Store(fmt.Sprintf("v2/convlog/%d", i)), IDs: ids, Rules: rules{founder: founder},
			Net: mailNet{w, i}, Dir: mailDir{w}, Now: w.clock, After: w.after,
			Letters: mailPost{w, i}, Spawn: func(f func()) { f() },
			Live:   func(n [32]byte) bool { return w.liveFor(i, n) },
			CardOf: func(node [32]byte, _ []byte) []byte { w.mu.Lock(); defer w.mu.Unlock(); return w.held[i][node] },
			TakeCard: func(env []byte, node [32]byte, _ []byte) bool {
				w.mu.Lock()
				defer w.mu.Unlock()
				w.takes++
				if string(env) != "X!" { // the card the owner signed; anything else does not verify
					return false
				}
				if w.cardKnown == nil {
					w.cardKnown = map[[32]byte]bool{}
				}
				w.cardKnown[node] = true
				return true
			},
			Groups:  func(id convlog.ConvID) (convlog.Conv, bool) { return w.group, id == w.group.ID },
			Members: func(convlog.Conv) [][32]byte { return pubs },
			Joined:  func() []convlog.Conv { return []convlog.Conv{w.group} },
			SharedGroups: func(p [32]byte) []convlog.Conv {
				for _, x := range pubs {
					if x == p {
						return []convlog.Conv{w.group}
					}
				}
				return nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		keys, err := chat.LoadMemberKeys(st.Store(fmt.Sprintf("v2/chat/member/%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		m.inbox = &chat.MemberInbox{Self: NodeOf(m.pub), Keys: keys, Seen: st.Store(fmt.Sprintf("v2/chat/seen/%d", i)), Now: w.clock, Handler: m.eng}
		w.ms = append(w.ms, m)
	}
	body := &convlog.MemberBody{Action: convlog.MemberRoster}
	for i, pub := range pubs {
		role := "member"
		if i == 0 {
			role = "owner"
		}
		body.Roster = append(body.Roster, &convlog.RosterEntry{Member: bytes.Clone(pub[:]), Role: role})
	}
	raw, err := proto.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	roster, _, err := w.ms[0].eng.Log().AppendKept(w.group, convlog.Draft{Kind: convlog.KindMember, Body: raw})
	if err != nil {
		t.Fatal(err)
	}
	records := [][]byte{roster}
	for i, m := range w.ms {
		if i > 0 {
			m.eng.Log().ImportHistory(w.group, [][]byte{roster})
		}
		seal, kem := m.inbox.Keys.Public()
		var q [16]byte
		q[0] = byte(i + 1)
		w.queue[q] = i
		anchor := bytes.Repeat([]byte{9}, 32)
		reach, _, err := m.eng.Log().AppendReach(w.group, convlog.EncodeReachBodyExt([]byte("card"), make([]byte, convlog.ReachSecretLen),
			make([]byte, 32), uint64(w.now.Add(24*time.Hour).Unix()), convlog.ReachExt{
				Anchors: []*convlog.ReachAnchor{{Node: anchor, Hs: anchor}},
				Queue:   &convlog.ReachQueue{Anchor: anchor, Queue: q[:], NotAfter: uint64(w.now.Add(30 * 24 * time.Hour).Unix())},
				SealKey: seal,
			}))
		if err != nil {
			t.Fatal(err)
		}
		keysEv, _, err := m.eng.Log().AppendMemberKeys(w.group, convlog.EncodeMemberKeysBody(kem))
		if err != nil {
			t.Fatal(err)
		}
		records = append(records, reach, keysEv)
	}
	for i, m := range w.ms {
		for _, r := range records {
			if _, _, err := m.eng.Log().Ingest(w.group, r); err != nil {
				t.Fatalf("member %d: %v", i, err)
			}
		}
	}
	return w
}

func (w *mailWorld) same(i, j int) bool {
	return bytes.Equal(w.ms[i].eng.Log().Digest(w.group), w.ms[j].eng.Log().Digest(w.group))
}

func (w *mailWorld) publish(i int, d convlog.Draft) {
	w.t.Helper()
	raw, _, err := w.ms[i].eng.Log().AppendKept(w.group, d)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.ms[i].eng.Publish(context.Background(), w.group, raw); err != nil {
		w.t.Fatal(err)
	}
}

func TestANewChannelAndPhotoReachEveryMemberByMail(t *testing.T) {
	w := newMailWorld(t, 5)
	ch, _, err := w.ms[0].eng.Log().AppendChannel(w.group, convlog.ChannelSpec{Name: "новости"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.ms[0].eng.Publish(context.Background(), w.group, ch); err != nil {
		t.Fatal(err)
	}
	photo := make([]byte, 47<<10)
	copy(photo, "\xff\xd8\xff\xe0")
	raw, _, err := w.ms[0].eng.Log().AppendGroupPhoto(w.group, photo)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.ms[0].eng.Publish(context.Background(), w.group, raw); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	for i := 1; i < 5; i++ {
		if !w.same(0, i) || !bytes.Equal(w.ms[i].eng.Log().GroupPhoto(w.group), photo) {
			t.Errorf("member %d did not get the channel and the photo", i)
		}
	}
}

func TestAnEventThatFitsNoMemberLetterIsNotWritten(t *testing.T) {
	w := newMailWorld(t, 2)
	photo := make([]byte, convlog.MaxPhotoBytes)
	copy(photo, "\xff\xd8\xff\xe0")
	if _, _, err := w.ms[0].eng.Log().AppendGroupPhoto(w.group, photo); err == nil {
		t.Error("a photo that fits no letter was written")
	}
}

// lagging appends n events of about 30 KiB at member 0, which nobody is told.
func (w *mailWorld) lagging(n int) {
	w.t.Helper()
	for i := 0; i < n; i++ {
		img := make([]byte, 30<<10)
		copy(img, "\x89PNG\r\n\x1a\n")
		img[100] = byte(i)
		if _, _, err := w.ms[0].eng.Log().AppendKept(w.group, convlog.Draft{Kind: 200, Body: img}); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestAMemberThirtyPagesBehindCatchesUp(t *testing.T) {
	w := newMailWorld(t, 2)
	w.lagging(30)
	w.ms[1].eng.SyncSpace(w.group)
	w.deliver()
	if !w.same(0, 1) {
		t.Fatal("not caught up")
	}
	if w.sent < 30 {
		t.Errorf("%d letters for 30 pages", w.sent)
	}
}

func TestALostPageIsAskedForAgain(t *testing.T) {
	w := newMailWorld(t, 2)
	w.ms[0].eng.Start()
	w.ms[1].eng.Start()
	defer w.ms[0].eng.Stop()
	defer w.ms[1].eng.Stop()
	w.pass(time.Minute)
	w.lagging(10)
	pages := 0
	w.lose = func(to int, m *chatpb.PersonalMessageProto) bool {
		s, err := convlog.DecodeSync(m.GetConvSync())
		if err != nil || s.GetEvents() == nil {
			return false
		}
		if !s.GetEvents().GetMore() {
			return false
		}
		pages++ // the page that would be answered with the request for the rest
		return pages == 1
	}
	w.ms[1].eng.SyncSpace(w.group)
	w.deliver()
	if w.same(0, 1) {
		t.Fatal("nothing was lost")
	}
	w.pass(PageWait + time.Minute) // well before the next round
	if !w.same(0, 1) {
		t.Error("the lost page was not asked for again")
	}
}

func TestTheRoundsRunByTheClock(t *testing.T) {
	w := newMailWorld(t, 2)
	w.ms[1].eng.SetWindowOpen(false)
	for _, m := range w.ms {
		m.eng.Start()
		defer m.eng.Stop()
	}
	w.pass(time.Minute) // the round at the start
	if w.sent == 0 {
		t.Fatal("no round at the start")
	}
	w.lagging(1) // told to nobody: member 0 finds that they differ, and its digest tells member 1
	w.pass(2*RoundEvery + time.Minute)
	if !w.same(0, 1) {
		t.Error("the rounds did not bring the event")
	}
	// the computer slept: a round at the wake, which asks whoever there is
	w.pass(2 * time.Hour)
	before := w.sent
	w.mu.Lock()
	w.now = w.now.Add(5 * time.Minute)
	w.mu.Unlock()
	w.pass(time.Minute)
	if w.sent == before {
		t.Error("no round after a sleep")
	}
}

// requests counts the requests for a comparison written to a member, which then never arrive.
func (w *mailWorld) requests(away int) *int {
	n := new(int)
	w.lose = func(to int, m *chatpb.PersonalMessageProto) bool {
		if to != away {
			return false
		}
		if s, err := convlog.DecodeSync(m.GetConvSync()); err == nil && s.GetWant() != nil {
			*n++
		}
		return true
	}
	return n
}

func TestAMemberAwayForADayGetsNoSyncRequest(t *testing.T) {
	w := newMailWorld(t, 4)
	w.requests(3)
	for _, m := range w.ms[:3] {
		m.eng.Start()
		defer m.eng.Stop()
	}
	w.pass(time.Minute) // the catching up at the start
	n := w.requests(3)
	for h := 0; h < 24; h++ {
		w.publish(0, convlog.Draft{Kind: 200, Body: []byte{byte(h)}})
		w.pass(time.Hour)
	}
	if *n != 0 {
		t.Errorf("%d requests into the queue of a member away for a day", *n)
	}
}

func TestOneRequestWaitsForAnAnswer(t *testing.T) {
	w := newMailWorld(t, 2)
	n := w.requests(1)
	w.ms[0].eng.Start()
	defer w.ms[0].eng.Stop()
	w.pass(time.Minute)
	w.publish(1, convlog.Draft{Kind: 200, Body: []byte("here")}) // seen, and nothing waits any more
	w.deliver()
	w.pass(SeenFor)
	if *n != 2 {
		t.Errorf("%d requests: one at the start and one after its letter", *n)
	}
}

func TestAMemberWithNothingNewSaysSo(t *testing.T) {
	w := newMailWorld(t, 2)
	same := 0
	w.lose = func(to int, m *chatpb.PersonalMessageProto) bool {
		if s, err := convlog.DecodeSync(m.GetConvSync()); err == nil && to == 0 && s.GetEvents() != nil && len(s.GetEvents().GetEvents()) == 0 {
			same++
		}
		return false
	}
	w.ms[0].eng.SyncSpace(w.group)
	w.deliver()
	if same != 1 {
		t.Errorf("%d answers that nothing is new", same)
	}
}

func TestOpeningASpaceStartsThePausesAgain(t *testing.T) {
	w := newMailWorld(t, 2)
	n := w.requests(1)
	for i := 1; i <= 4; i++ {
		w.ms[0].eng.SyncSpace(w.group)
		w.ms[0].eng.SyncSpace(w.group) // within openGap
		w.deliver()
		if *n != i {
			t.Fatalf("opening %d: %d requests", i, *n)
		}
		w.pass(openGap + time.Second)
	}
}

func TestARequestThatDidNotLeaveDoesNotWait(t *testing.T) {
	w := newMailWorld(t, 2)
	w.ms[0].eng.Start()
	defer w.ms[0].eng.Stop()
	w.pass(time.Minute)
	w.publish(1, convlog.Draft{Kind: 200, Body: []byte("here")})
	w.deliver()
	w.down = true
	w.pass(RoundEvery) // the request of this round goes nowhere
	w.down = false
	n := w.requests(1)
	w.pass(RoundEvery)
	if *n != 1 {
		t.Errorf("%d requests in the round after the network came back", *n)
	}
}

func TestAQuietSpaceIsComparedEverySixHours(t *testing.T) {
	w := newMailWorld(t, 2)
	w.ms[0].eng.Start()
	defer w.ms[0].eng.Stop()
	w.pass(time.Minute)
	w.requests(1) // its letters are lost for an hour: it drops out of sight
	w.pass(time.Hour)
	w.lose = nil
	raw, _, err := w.ms[1].eng.Log().AppendKept(w.group, convlog.Draft{Kind: 200, Body: []byte("lost")})
	if err != nil || len(raw) == 0 {
		t.Fatal(err)
	}
	w.pass(3 * time.Hour)
	if w.same(0, 1) {
		t.Fatal("asked a member out of sight before the quiet round")
	}
	w.pass(3 * time.Hour)
	if !w.same(0, 1) {
		t.Error("the quiet round did not compare")
	}
}

func TestTheClockOfAnAnchorMayBeAFewMinutesOff(t *testing.T) {
	for _, c := range []struct {
		skew time.Duration
		seen bool
	}{{5 * time.Minute, true}, {-(SeenFor + 5*time.Minute - RoundEvery), true}, {-(SeenFor + ClockSkew + 5*time.Minute), false}, {time.Hour, false}} {
		w := newMailWorld(t, 2)
		w.skew = c.skew
		w.ms[0].eng.Start()
		w.pass(time.Minute)
		if _, _, err := w.ms[1].eng.Log().AppendKept(w.group, convlog.Draft{Kind: 200, Body: []byte("new")}); err != nil {
			t.Fatal(err)
		}
		w.lagging(1) // member 0 knows that they differ
		w.pass(RoundEvery)
		w.ms[0].eng.Stop()
		if w.same(0, 1) != c.seen {
			t.Errorf("anchor clock off by %v: compared %v, want %v", c.skew, w.same(0, 1), c.seen)
		}
	}
}

// wants counts the requests for a comparison that are written, by anybody to anybody.
func (w *mailWorld) wants() *int {
	n := new(int)
	w.lose = func(_ int, m *chatpb.PersonalMessageProto) bool {
		if s, err := convlog.DecodeSync(m.GetConvSync()); err == nil && s.GetWant() != nil {
			*n++
		}
		return false
	}
	return n
}

func TestAMemberWhoMatchesIsNotAskedByTheClock(t *testing.T) {
	w := newMailWorld(t, 2)
	for _, m := range w.ms {
		m.eng.Start()
		defer m.eng.Stop()
	}
	w.pass(time.Minute)
	n := w.wants()
	w.pass(QuietEvery - time.Hour)
	if *n != 0 {
		t.Errorf("%d requests between two members who match", *n)
	}
}

func TestADayOfASpaceWithEverybodyInTheNetwork(t *testing.T) {
	for _, size := range []int{2, 4, 8} {
		w := newMailWorld(t, size)
		for _, m := range w.ms {
			m.eng.Start()
		}
		w.pass(time.Minute)
		before := w.sent
		n := w.wants()
		w.pass(24 * time.Hour)
		for _, m := range w.ms {
			m.eng.Stop()
		}
		per := (w.sent - before) / size
		t.Logf("%d members, quiet: %d letters and %d requests a day by one node", size, per, *n/size)
		if per > DailyAsks {
			t.Errorf("%d members: %d letters a day by one node", size, per)
		}
	}
}

// A space where somebody writes every ten minutes: the digests keep changing.
func TestADayOfABusySpaceStaysWithinTheRequests(t *testing.T) {
	w := newMailWorld(t, 8)
	for _, m := range w.ms {
		m.eng.Start()
		defer m.eng.Stop()
	}
	w.pass(time.Minute)
	by := map[int]int{}
	w.lose = func(to int, m *chatpb.PersonalMessageProto) bool {
		if s, err := convlog.DecodeSync(m.GetConvSync()); err == nil && s.GetWant() != nil {
			by[to]++
		}
		return false
	}
	before := w.sent
	for i := 0; i < 144; i++ {
		w.publish(i%8, convlog.Draft{Kind: 200, Body: []byte{byte(i)}})
		w.pass(10 * time.Minute)
	}
	total := 0
	for _, n := range by {
		total += n
	}
	t.Logf("busy: %d letters, of them %d events, and %d requests a day by one node", (w.sent-before)/8, 144*7/8, total/8)
	if total/8 > DailyAsks {
		t.Errorf("%d requests a day by one node", total/8)
	}
}

// A member who always differs is asked once a round, and a round is half an hour.
func TestTheClockAsksEveryHalfHour(t *testing.T) {
	w := newMailWorld(t, 2)
	w.ms[0].eng.Start()
	defer w.ms[0].eng.Stop()
	w.pass(time.Minute)
	n := new(int)
	w.lose = func(to int, m *chatpb.PersonalMessageProto) bool {
		if s, err := convlog.DecodeSync(m.GetConvSync()); err == nil && to == 1 && s.GetWant() != nil {
			*n++
		}
		return false
	}
	for i := 0; i < 36; i++ {
		if _, _, err := w.ms[0].eng.Log().AppendKept(w.group, convlog.Draft{Kind: 200, Body: []byte{byte(i)}}); err != nil {
			t.Fatal(err)
		}
		w.pass(5 * time.Minute)
	}
	if *n < 5 || *n > 7 {
		t.Errorf("%d requests in three hours", *n)
	}
}

func TestPastTheDailyRequestsOnlyOpeningAsks(t *testing.T) {
	w := newMailWorld(t, 2)
	n := w.requests(1)
	w.ms[0].eng.Start()
	defer w.ms[0].eng.Stop()
	w.pass(time.Minute)
	wake := func(times int) {
		for i := 0; i < times; i++ {
			w.mu.Lock()
			w.now = w.now.Add(3 * time.Minute)
			w.mu.Unlock()
			w.pass(time.Minute)
		}
	}
	wake(200)
	if *n != DailyAsks {
		t.Fatalf("%d requests by 200 wakes", *n)
	}
	w.ms[0].eng.SyncSpace(w.group)
	w.deliver()
	if *n != DailyAsks+1 {
		t.Errorf("opening the space: %d requests", *n)
	}
	w.pass(24 * time.Hour)
	before := *n
	wake(1)
	if *n != before+1 {
		t.Errorf("the next day: %d requests by a wake", *n-before)
	}
}

func TestARoundAsksThreeMembers(t *testing.T) {
	w := newMailWorld(t, 7)
	asked := map[int]bool{}
	w.lose = func(to int, _ *chatpb.PersonalMessageProto) bool { asked[to] = true; return true }
	w.ms[0].eng.SyncSpace(w.group)
	if len(asked) != RoundPeers {
		t.Errorf("%d members asked", len(asked))
	}
}

func TestALiveSessionCostsNoLetter(t *testing.T) {
	w := newMailWorld(t, 3)
	w.live = true
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte("x")})
	w.ms[1].eng.SyncSpace(w.group)
	if w.sent != 0 || w.direct == 0 {
		t.Errorf("%d letters, %d direct messages", w.sent, w.direct)
	}
}

// A member of a space is no contact: its letters carry nothing of a direct chat.
func TestALetterOfAMemberCarriesNothingOfADirectChat(t *testing.T) {
	w := newMailWorld(t, 2)
	e, other := w.ms[0].eng, w.ms[1]
	hello := func(c convlog.Conv) *chatpb.PersonalMessageProto {
		b, err := convlog.EncodeSync(other.eng.Log().Hello([]convlog.Conv{c}))
		if err != nil {
			t.Fatal(err)
		}
		return &chatpb.PersonalMessageProto{ConvSync: b}
	}
	if !e.Admits(other.pub, hello(w.group)) {
		t.Error("the shared space was refused")
	}
	if e.Admits(other.pub, hello(other.eng.DM(w.ms[0].pub))) {
		t.Error("a direct chat was admitted")
	}
	if e.Admits([32]byte{1}, hello(w.group)) {
		t.Error("a stranger was admitted")
	}
}
