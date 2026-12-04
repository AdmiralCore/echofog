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
	timers       []mailTimer
	ms           []*mailMember
	group        convlog.Conv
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
	env, err := chat.SealMember(p.w.ms[p.from].self, to, content, p.w.clock())
	if err != nil {
		return err
	}
	p.w.mu.Lock()
	defer p.w.mu.Unlock()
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

type mailNet struct{ w *mailWorld }

func (n mailNet) Send(context.Context, [32]byte, *chatpb.PersonalMessageProto) error {
	n.w.mu.Lock()
	defer n.w.mu.Unlock()
	n.w.direct++
	return nil // no contact of the receiver: it never arrives
}

type mailDir struct{ w *mailWorld }

func (d mailDir) Pub(_ context.Context, node [32]byte) ([32]byte, error) {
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
		if len(w.mail) == 0 {
			w.mu.Unlock()
			return
		}
		b := w.mail[0]
		w.mail = w.mail[1:]
		w.mu.Unlock()
		ctx := mailbox.WithStored(context.Background(), [][]byte{b.blob}, []uint64{uint64(b.stored.Unix())})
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
			Net: mailNet{w}, Dir: mailDir{w}, Now: w.clock, After: w.after,
			Letters: mailPost{w, i}, Spawn: func(f func()) { f() },
			Live:    func([32]byte) bool { return w.live },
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
	w.ms[1].eng.Start()
	defer w.ms[1].eng.Stop()
	w.pass(time.Minute) // the round at the start
	if w.sent == 0 {
		t.Fatal("no round at the start")
	}
	// long after the last letter of member 0 nothing is asked by the clock
	w.pass(3 * RoundEvery)
	before := w.sent
	w.pass(3 * RoundEvery)
	if w.sent != before {
		t.Errorf("%d letters to a member who is not seen", w.sent-before)
	}
	// member 0 writes: it is in the network, and the next round asks it for the rest
	w.lagging(1)
	w.publish(0, convlog.Draft{Kind: 200, Body: []byte("x")})
	w.deliver()
	w.lagging(1) // told to nobody
	w.pass(RoundEvery)
	if !w.same(0, 1) {
		t.Error("the round did not bring the event of a member who was seen")
	}
	// the computer slept: a round at the wake, which asks whoever there is
	w.pass(2 * time.Hour)
	before = w.sent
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
	ask := func(after time.Duration, want int) {
		t.Helper()
		w.pass(after)
		w.ms[0].eng.SyncSpace(w.group)
		w.deliver()
		if *n != want {
			t.Fatalf("after %v more: %d requests, want %d", after, *n, want)
		}
	}
	ask(0, 1)
	ask(30*time.Minute, 1)
	ask(41*time.Minute, 2)            // an hour of waiting and ten minutes of pause
	ask(AnswerWait+50*time.Minute, 2) // then an hour of pause
	ask(11*time.Minute, 3)
	ask(AnswerWait+5*time.Hour, 3) // then six
	ask(time.Hour+time.Minute, 4)
	// an answer ends the waiting
	w.lose = nil
	w.publish(1, convlog.Draft{Kind: 200, Body: []byte("back")})
	w.deliver()
	n = w.requests(1)
	ask(openGap+time.Minute, 1)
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
