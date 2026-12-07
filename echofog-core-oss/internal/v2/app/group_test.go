package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// ---- several nodes with groups over one in-memory chat/2 --------------------------------------------------------

// gclock is a clock the tests move.
type gclock struct{ off atomic.Int64 }

func (c *gclock) Now() time.Time { return testNow.Add(time.Duration(c.off.Load())) }

type gNode struct {
	pub       [32]byte
	priv      ed25519.PrivateKey
	node      [32]byte
	eng       *convsync.Engine
	app       *app.App
	book      *app.GroupBook
	rig       *rig
	hold      *holder // the files this node shares
	fileDir   string
	bookStore *memKV
	prefs     *convsync.Prefs // this device's notification choices: they outlive a restart
	world     *gWorld
	sent      int // letters sent to the node
}

type gLetter struct {
	from, to [32]byte
	pm       *chatpb.PersonalMessageProto
	letter   bool // it came into the queue of a member of the space
}

type gWorld struct {
	t          *testing.T
	mu         sync.Mutex
	queue      []gLetter
	nodes      map[[32]byte]*gNode
	pubs       map[[32]byte][32]byte
	seq        uint64
	clk        *gclock
	timers     *gTimers         // the profile timers, on clk
	toNode     map[[32]byte]int // letters delivered to each node
	fw         *world           // the files of the nodes, for the fake files/2
	fileOffers int              // personal file offers sent (a file in a group sends none)
	sentLog    []gLetter        // every letter ever sent, in order (the tests of a stage read what a node answered)
	// drop loses a letter on the way: it is sent (and logged), and does not arrive
	drop func(gLetter) bool
	// outbox says where a sent message is, as chat/2 does; nil: it knows of none
	outbox func([16]byte) (chat.State, bool)
	// session says whether two nodes hold a session; unseen whether a member has not been heard of
	session func(a, b [32]byte) bool
	unseen  func([32]byte) bool
}

type gPort struct {
	w    *gWorld
	self [32]byte
}

func (p *gPort) Send(_ context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	p.w.mu.Lock()
	defer p.w.mu.Unlock()
	p.w.seq++
	var id [16]byte
	binary.BigEndian.PutUint64(id[8:], p.w.seq)
	if m.GetType() == chatpb.PersonalMessageType_MSG_TYPE_FILE {
		p.w.fileOffers++
	}
	p.w.queue = append(p.w.queue, gLetter{from: p.self, to: to, pm: proto.Clone(m).(*chatpb.PersonalMessageProto)})
	p.w.sentLog = append(p.w.sentLog, p.w.queue[len(p.w.queue)-1])
	p.w.toNode[to]++
	return id, nil
}

func (p *gPort) Status(id [16]byte) (chat.State, bool) {
	p.w.mu.Lock()
	f := p.w.outbox
	p.w.mu.Unlock()
	if f == nil {
		return 0, false
	}
	return f(id)
}

type engNet struct{ p *gPort }

func (n engNet) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) error {
	_, err := n.p.Send(ctx, to, m)
	return err
}

func (w *gWorld) Pub(_ context.Context, node [32]byte) ([32]byte, error) {
	if pub, ok := w.pubs[node]; ok {
		return pub, nil
	}
	return [32]byte{}, errors.New("unknown")
}

func (w *gWorld) drain() {
	w.t.Helper()
	for i := 0; i < 20000; i++ {
		w.mu.Lock()
		if len(w.queue) == 0 {
			w.mu.Unlock()
			return
		}
		l := w.queue[0]
		w.queue = w.queue[1:]
		dst := w.nodes[l.to]
		drop := w.drop
		w.mu.Unlock()
		if dst == nil || (drop != nil && drop(l)) {
			continue
		}
		if l.letter {
			_ = dst.app.SpaceLetters().TakeMember(context.Background(), w.pubs[l.from], l.pm)
			continue
		}
		dst.app.OnIncoming(context.Background(), l.from, l.pm)
	}
	w.t.Fatal("the network never went quiet")
}

// groupWorldConfig lets a test change the configuration of every app of the next world (tests run one
// after the other, and a test puts it back).
var groupWorldConfig func(*app.Config)

func newGroupWorld(t *testing.T, n int) (*gWorld, []*gNode) {
	t.Helper()
	w := &gWorld{t: t, nodes: map[[32]byte]*gNode{}, pubs: map[[32]byte][32]byte{}, clk: &gclock{}, toNode: map[[32]byte]int{}, fw: newWorld()}
	w.timers = &gTimers{clk: w.clk}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); sk.Destroy() })
	var out []*gNode
	for i := 0; i < n; i++ {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		g := &gNode{priv: priv, world: w}
		copy(g.pub[:], pub)
		g.node = convsync.NodeOf(g.pub)
		w.pubs[g.node] = g.pub
		port := &gPort{w: w, self: g.node}
		sign := func(b []byte) ([]byte, error) { return ed25519.Sign(g.priv, b), nil }
		rg := newRig(t, app.ModePublic)
		g.bookStore = newKV()
		book, err := app.NewGroupBook(app.BookConfig{Pub: g.pub, Sign: sign, Store: g.bookStore, Clock: w.clk})
		if err != nil {
			t.Fatal(err)
		}
		g.book = book
		g.rig = rg
		g.hold = &holder{}
		g.fileDir = t.TempDir()
		eng, err := convsync.New(convsync.Config{
			Pub: g.pub, Sign: sign, Store: groupLogStore(newKV()), IDs: ids, Net: engNet{port}, Dir: w,
			Rules: book.Rules(), Groups: book.Conv, Members: book.Members, SharedGroups: book.SharedGroups,
			Now: w.clk.Now,
		})
		if err != nil {
			t.Fatal(err)
		}
		g.eng = eng
		g.prefs = convsync.NewPrefs(newKV())
		cfg := app.Config{
			Runtime: rg.rt, Links: rg.ln, Store: rg.kv, Clock: w.clk, Self: g.node, CallPeer: types.PeerPubKeyToID(types.PeerPublicKey(g.pub)),
			Mode: app.ModePublic, Version: "0.3.0",
			Convs: eng, Groups: book, Chat: port, DoorSign: sign, DoorPub: g.pub,
			Files: g.hold, FileNet: &fakeFiles{w: w.fw, self: g.node, confirm: true}, FileDir: g.fileDir,
			Prefs:        g.prefs,
			PubOf:        func(ctx context.Context, n [32]byte) ([32]byte, error) { return w.Pub(ctx, n) },
			ProfileAfter: w.timers.after,
		}
		if groupWorldConfig != nil {
			groupWorldConfig(&cfg)
		}
		a, err := app.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		g.app = a
		// give the open source files back before the temporary directory goes: Windows cannot delete an open file
		t.Cleanup(func() {
			_ = a.Stop(context.Background())
			ts, _ := a.ListFileTransfers("")
			for _, tr := range ts {
				_ = a.CancelFile(tr.ID)
			}
		})
		w.nodes[g.node] = g
		w.fw.mu.Lock()
		w.fw.nodes[g.node] = &fileNode{node: g.node, hold: g.hold, app: a}
		w.fw.mu.Unlock()
		out = append(out, g)
	}
	return w, out
}

// befriend adds o to g's contacts.
func (g *gNode) befriend(t *testing.T, o *gNode) {
	t.Helper()
	url := "echofog://join?v=2&card=" + hex.EncodeToString(o.node[:4])
	g.rig.ln.preview[url] = &links.Preview{Kind: links.KindContact, Node: o.node, Device: o.node, NotAfter: testNow.Add(time.Hour)}
	g.rig.ln.peer = node.Peer{Node: node.NodeID(o.node), Device: node.DeviceID(o.node)}
	if _, err := g.app.AddByLink(context.Background(), url); err != nil {
		t.Fatalf("AddByLink: %v", err)
	}
}

func (g *gNode) nodeHex() string { return hex.EncodeToString(g.node[:]) }

func gref(id, channel string) app.ChatRef {
	return app.ChatRef{Kind: "group", ID: id, Channel: channel}
}

// team makes a private group of alice and the others, all let in by open invitations.
func team(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	w, ns := newGroupWorld(t, n)
	ctx := context.Background()
	g, err := ns[0].app.CreateGroup(ctx, "Команда", "рабочий чат", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	for _, m := range ns[1:] {
		inv, err := ns[0].app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
		if err != nil {
			t.Fatalf("GroupInviteCreate: %v", err)
		}
		if _, err := m.app.JoinGroup(ctx, inv.Link); err != nil {
			t.Fatalf("JoinGroup: %v", err)
		}
		w.drain()
	}
	return w, ns, g.ID
}

func memberRoles(t *testing.T, n *gNode, id string) map[string]string {
	t.Helper()
	ms, err := n.app.GroupMembers(id)
	if err != nil {
		t.Fatalf("GroupMembers: %v", err)
	}
	out := map[string]string{}
	for _, m := range ms {
		out[m.Node] = m.Role
	}
	return out
}

// ---- tests -----------------------------------------------------------------------------------------------------

func TestCreateGroupListsItWithItsOwner(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	a := ns[0]
	g, err := a.app.CreateGroup(context.Background(), "Друзья", "обо всём", app.GroupPrivate)
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if g.ID == "" || g.Title != "Друзья" || g.Kind != app.GroupPrivate || !g.Owner || g.Members != 1 || g.Role != "owner" {
		t.Fatalf("group %+v", g)
	}
	list, err := a.app.Groups()
	if err != nil || len(list) != 1 || list[0].ID != g.ID {
		t.Fatalf("Groups %+v, %v", list, err)
	}
	ms, err := a.app.GroupMembers(g.ID)
	if err != nil || len(ms) != 1 || !ms[0].Self || !ms[0].Owner || ms[0].Node != a.nodeHex() {
		t.Fatalf("members %+v, %v", ms, err)
	}
	chats, err := a.app.Conversations()
	if err != nil || len(chats) != 1 || chats[0].Kind != "group" || chats[0].Name != "Друзья" || chats[0].Ref != gref(g.ID, "") {
		t.Fatalf("chat list %+v, %v", chats, err)
	}
}

func TestCreateGroupRefusesBadData(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	ctx := context.Background()
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	for name, c := range map[string][3]string{
		"empty title": {"", "", app.GroupPrivate},
		"blank title": {"   ", "", app.GroupPrivate},
		"long title":  {string(long), "", app.GroupPrivate},
		"control":     {"a\x00b", "", app.GroupPrivate},
		"bad kind":    {"x", "", "swarm"},
	} {
		if _, err := ns[0].app.CreateGroup(ctx, c[0], c[1], c[2]); !errors.Is(err, app.ErrBadGroup) {
			t.Errorf("%s: got %v, want ErrBadGroup", name, err)
		}
	}
}

func TestInvitedMembersJoinAndTalk(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	for _, n := range ns {
		if got := len(memberRoles(t, n, id)); got != 3 {
			t.Fatalf("a member sees %d members, want 3", got)
		}
	}
	if _, err := alice.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "всем привет"}); err != nil {
		t.Fatalf("alice sends: %v", err)
	}
	if _, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "и вам"}); err != nil {
		t.Fatalf("bob sends: %v", err)
	}
	w.drain()
	for _, n := range []*gNode{alice, bob, carol} {
		page, err := n.app.ChatHistory(ctx, gref(id, ""), "", 20)
		if err != nil || len(page.Messages) != 2 {
			t.Fatalf("history %+v, %v", page, err)
		}
	}
	list, _ := carol.app.Groups()
	if len(list) != 1 || list[0].Members != 3 || list[0].Pending || list[0].Role != "member" || list[0].Owner {
		t.Fatalf("carol's group %+v", list)
	}
}

// A refusal that this device can tell (PHONE-JOIN-LINK-1) says what it is; it is an ErrInvite still, and
// join and inspect say the same of one link. What the members decide later stays silent (AD20).
func TestLocalInviteFailuresAreRefusalsOfTheirOwnKind(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	good, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	forged := good.Link[:len(good.Link)-6] + "AAAAAA"
	links := map[string]string{
		"empty":   "",
		"garbage": "echofog://x",
		"prefix":  "echofog-group:2:",
		"forged":  forged,
		"long":    "echofog-group:2:" + string(make([]byte, 9000)),
	}
	for name, l := range links {
		_, jerr := bob.app.JoinGroup(ctx, l)
		_, ierr := bob.app.InspectGroupInvite(l)
		if !errors.Is(jerr, app.ErrInviteBroken) || !errors.Is(ierr, app.ErrInviteBroken) || !errors.Is(jerr, app.ErrInvite) {
			t.Errorf("%s: join %v, inspect %v, want ErrInviteBroken", name, jerr, ierr)
		}
	}
	// a term that ran out is told apart from a damaged link
	w.clk.off.Store(int64(2 * time.Minute))
	if _, err := bob.app.JoinGroup(ctx, good.Link); !errors.Is(err, app.ErrInviteExpired) || errors.Is(err, app.ErrInviteBroken) {
		t.Errorf("expired: %v", err)
	}
}

func TestRemoteInviteFailuresLookTheSameToTheJoiner(t *testing.T) {
	// A revoked invitation and one used up get no answer from the maker: no message comes back and the group
	// does not grow (AD20). The call works and the group waits as pending. A ban is the one exception: the maker
	// sends one refusal, without detail (JOIN-REFUSE-NAMED-1), and a copy whose own log holds it says so itself (JOIN-REFUSE-1).
	app.SetBanAnswerWait(t, 100*time.Millisecond)
	w, ns := newGroupWorld(t, 5)
	alice, bob, carol, dave, erin := ns[0], ns[1], ns[2], ns[3], ns[4]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)

	revoked, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err := alice.app.GroupInviteRevoke(ctx, g.ID, revoked.Nonce); err != nil {
		t.Fatal(err)
	}
	once, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Uses: 1})
	if _, err := erin.app.JoinGroup(ctx, once.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if len(memberRoles(t, alice, g.ID)) != 2 {
		t.Fatal("the first use of the invitation must let erin in")
	}
	open, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err := alice.app.GroupRemove(ctx, g.ID, erin.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()

	before := len(memberRoles(t, alice, g.ID))
	type outcome struct {
		err     error
		pending bool
		replies int
	}
	try := func(n *gNode, link string) outcome {
		w.mu.Lock()
		base := w.toNode[n.node]
		w.mu.Unlock()
		info, err := n.app.JoinGroup(ctx, link)
		w.drain()
		w.mu.Lock()
		got := w.toNode[n.node] - base
		w.mu.Unlock()
		return outcome{err, info.Pending, got}
	}
	o1 := try(bob, revoked.Link)
	o2 := try(carol, once.Link)
	o3 := try(erin, open.Link) // banned
	for i, o := range []outcome{o1, o2} {
		if o.err != nil || !o.pending || o.replies != 0 {
			t.Errorf("case %d: %+v, want no error, pending, nothing sent back", i, o)
		}
	}
	if !errors.Is(o3.err, app.ErrRemovedHere) || o3.replies != 1 {
		t.Errorf("banned: %+v, want ErrRemovedHere, one refusal sent back", o3)
	}
	if got := len(memberRoles(t, alice, g.ID)); got != before {
		t.Errorf("the group grew from %d to %d", before, got)
	}
	for _, n := range []*gNode{bob, carol} {
		list, _ := n.app.Groups()
		if len(list) != 1 || !list[0].Pending {
			t.Errorf("a refused newcomer's group list: %+v", list)
		}
	}
	if list, _ := erin.app.Groups(); len(list) != 1 || list[0].Pending || list[0].Ended != "banned" {
		t.Errorf("the banned newcomer's group list: %+v", list)
	}
	_ = dave
}

func TestRemoteRefusalsAreAlikeInParallel(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	_ = alice.app.GroupInviteRevoke(ctx, g.ID, inv.Nonce)
	var wg sync.WaitGroup
	errs := make([]error, 16)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = bob.app.JoinGroup(ctx, inv.Link)
		}(i)
	}
	wg.Wait()
	w.drain()
	for i, err := range errs {
		if err != nil {
			t.Errorf("parallel join %d: %v", i, err)
		}
	}
	if len(memberRoles(t, alice, g.ID)) != 1 {
		t.Fatal("the revoked invitation let somebody in")
	}
}

func TestInviteWithApprovalWaitsForADecision(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true, Label: "для друзей"})
	if err != nil {
		t.Fatal(err)
	}
	pv, err := bob.app.InspectGroupInvite(inv.Link)
	if err != nil || pv.Title != "По заявкам" || !pv.Approval || pv.Member {
		t.Fatalf("preview %+v, %v", pv, err)
	}
	for _, n := range []*gNode{bob, carol} {
		info, err := n.app.JoinGroup(ctx, inv.Link)
		if err != nil || !info.Pending {
			t.Fatalf("JoinGroup: %+v, %v", info, err)
		}
	}
	w.drain()
	reqs, err := alice.app.GroupJoinRequests(g.ID)
	if err != nil || len(reqs) != 2 {
		t.Fatalf("requests %+v, %v", reqs, err)
	}
	if got := len(memberRoles(t, alice, g.ID)); got != 1 {
		t.Fatalf("a request let somebody in: %d members", got)
	}
	if err := alice.app.GroupJoinDecide(ctx, g.ID, bob.nodeHex(), true); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if err := alice.app.GroupJoinDecide(ctx, g.ID, carol.nodeHex(), false); err != nil {
		t.Fatalf("decline: %v", err)
	}
	w.drain()
	if roles := memberRoles(t, alice, g.ID); len(roles) != 2 || roles[bob.nodeHex()] != "member" {
		t.Fatalf("members after the decisions: %v", roles)
	}
	if len(memberRoles(t, bob, g.ID)) != 2 {
		t.Fatal("bob must see the group after being accepted")
	}
	if left, _ := alice.app.GroupJoinRequests(g.ID); len(left) != 0 {
		t.Fatalf("requests left: %+v", left)
	}
	if list, _ := bob.app.Groups(); len(list) != 1 || list[0].Pending {
		t.Fatalf("bob's list %+v", list)
	}
	if err := alice.app.GroupJoinDecide(ctx, g.ID, carol.nodeHex(), true); err == nil {
		t.Fatal("a declined request must be gone")
	}
}

func TestPlainMembersCannotManage(t *testing.T) {
	_, ns, id := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	if err := bob.app.GroupSetRole(ctx, id, carol.nodeHex(), "admin"); err == nil {
		t.Error("a member gave a role")
	}
	if err := bob.app.GroupRemove(ctx, id, carol.nodeHex(), false); err == nil {
		t.Error("a member removed another")
	}
	if _, err := bob.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "x", Name: "x"}); !errors.Is(err, app.ErrNoRight) {
		t.Errorf("a member made a channel: %v", err)
	}
	if _, err := bob.app.GroupRoleSave(ctx, id, app.GroupRole{ID: "boss", Rank: 40, Perms: 1}); !errors.Is(err, app.ErrNoRight) {
		t.Errorf("a member defined a role: %v", err)
	}
	if err := bob.app.GroupTimeout(ctx, id, carol.nodeHex(), 5); err == nil {
		t.Error("a member gave a timeout")
	}
	if err := bob.app.GroupTransfer(ctx, id, carol.nodeHex()); err == nil {
		t.Error("a member handed the group over")
	}
}

func TestRolesRankAndCustomRoles(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := alice.app.GroupSetRole(ctx, id, bob.nodeHex(), "admin"); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	w.drain()
	if got := memberRoles(t, carol, id)[bob.nodeHex()]; got != "admin" {
		t.Fatalf("carol sees bob as %q", got)
	}
	// an admin makes a custom role below their rank and gives it
	role, err := bob.app.GroupRoleSave(ctx, id, app.GroupRole{ID: "helper", Title: "Помощник", Color: 0x00ff00, Rank: 20, Perms: convlog.PermSend | convlog.PermDelete})
	if err != nil {
		t.Fatalf("RoleSave: %v", err)
	}
	if role.ID != "helper" || role.Builtin {
		t.Fatalf("role %+v", role)
	}
	if err := bob.app.GroupSetRole(ctx, id, carol.nodeHex(), "helper"); err != nil {
		t.Fatalf("give role: %v", err)
	}
	w.drain()
	roles, err := alice.app.GroupRoles(id)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range roles {
		if r.ID == "helper" && r.Title == "Помощник" && !r.Builtin && r.Rank == 20 {
			found = true
		}
		if r.ID == "owner" && !r.Builtin {
			t.Errorf("owner role not built in: %+v", r)
		}
	}
	if !found {
		t.Fatalf("roles %+v", roles)
	}
	if got := memberRoles(t, alice, id)[carol.nodeHex()]; got != "helper" {
		t.Fatalf("carol is %q", got)
	}
	// an admin cannot touch the owner, nor give a role above their own
	if err := bob.app.GroupSetRole(ctx, id, alice.nodeHex(), "member"); err == nil {
		t.Error("an admin demoted the owner")
	}
	if _, err := bob.app.GroupRoleSave(ctx, id, app.GroupRole{ID: "big", Rank: 60, Perms: 1}); err == nil {
		t.Error("an admin made a role above their rank")
	}
	// the role goes: carol is a member again
	if err := bob.app.GroupRoleRemove(ctx, id, "helper"); err != nil {
		t.Fatalf("RoleRemove: %v", err)
	}
	w.drain()
	if got := memberRoles(t, alice, id)[carol.nodeHex()]; got != "member" {
		t.Fatalf("after the role went, carol is %q", got)
	}
}

func TestChannelsAndTheirRights(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	ch, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "news", Name: "Новости", ReadOnly: true})
	if err != nil {
		t.Fatalf("ChannelSave: %v", err)
	}
	if ch.ID != "news" || !ch.ReadOnly {
		t.Fatalf("channel %+v", ch)
	}
	w.drain()
	chans, err := bob.app.GroupChannels(id)
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, c := range chans {
		if c.ID == "news" {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("bob does not see the channel: %+v", chans)
	}
	if _, err := bob.app.ChatSend(ctx, gref(id, "news"), app.SendReq{Text: "я тоже"}); err == nil {
		t.Fatal("a member wrote in a read-only channel")
	}
	if _, err := alice.app.ChatSend(ctx, gref(id, "news"), app.SendReq{Text: "новость дня"}); err != nil {
		t.Fatalf("the owner writes in it: %v", err)
	}
	w.drain()
	page, err := bob.app.ChatHistory(ctx, gref(id, "news"), "", 10)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("bob reads the channel: %+v, %v", page, err)
	}
	if r, err := bob.app.GroupRights(id, "news"); err != nil || r.Send || !r.Member {
		t.Fatalf("bob's rights in it: %+v, %v", r, err)
	}
	if r, err := bob.app.GroupRights(id, ""); err != nil || !r.Send {
		t.Fatalf("bob's rights in the main channel: %+v, %v", r, err)
	}
	// a voice room, a category, an order
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "talk", Name: "Разговоры", Voice: true}); err != nil {
		t.Fatalf("voice room: %v", err)
	}
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "work", Name: "Работа", Category: true}); err != nil {
		t.Fatalf("category: %v", err)
	}
	if err := alice.app.GroupChannelPlace(ctx, id, "news", "work"); err != nil {
		t.Fatalf("place: %v", err)
	}
	if err := alice.app.GroupChannelMove(ctx, id, "talk", 0); err != nil {
		t.Fatalf("move: %v", err)
	}
	w.drain()
	chans, _ = bob.app.GroupChannels(id)
	for _, c := range chans {
		if c.ID == "news" && c.Parent != "work" {
			t.Errorf("the channel is not in its category: %+v", c)
		}
	}
	if err := alice.app.GroupChannelRemove(ctx, id, "talk"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	w.drain()
	chans, _ = bob.app.GroupChannels(id)
	for _, c := range chans {
		if c.ID == "talk" {
			t.Errorf("a removed channel is listed: %+v", c)
		}
	}
}

func TestCategoriesSetupAndMainChannel(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "chat", Name: "Чат"}); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	cats, err := alice.app.GroupCategoriesSetup(ctx, id, "Текстовые", "Голосовые")
	if err != nil || len(cats) != 2 {
		t.Fatalf("setup %v, %v", cats, err)
	}
	w.drain()
	chans, _ := bob.app.GroupChannels(id)
	parents := map[string]string{}
	for _, c := range chans {
		parents[c.ID] = c.Parent
	}
	if parents["chat"] != cats[0] || parents["room"] != cats[1] {
		t.Fatalf("channels not under their categories: %v, categories %v", parents, cats)
	}
	if err := alice.app.GroupMainChannelSave(ctx, id, convlog.ChannelSpec{Name: "Общий", Topic: "главное"}); err != nil {
		t.Fatalf("main save: %v", err)
	}
	w.drain()
	main, err := bob.app.GroupMainChannel(id)
	if err != nil || main.Name != "Общий" || main.Topic != "главное" {
		t.Fatalf("main channel %+v, %v", main, err)
	}
	if err := bob.app.GroupMainChannelSave(ctx, id, convlog.ChannelSpec{Name: "Мой"}); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a member renamed the main channel: %v", err)
	}
}

func TestRemoveBanAndTimeout(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	// a timeout keeps bob from writing, until it is lifted
	if err := alice.app.GroupTimeout(ctx, id, bob.nodeHex(), 10); err != nil {
		t.Fatalf("timeout: %v", err)
	}
	w.drain()
	if _, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "можно?"}); err == nil {
		t.Fatal("a member in a timeout wrote")
	}
	ms, _ := carol.app.GroupMembers(id)
	var until int64
	for _, m := range ms {
		if m.Node == bob.nodeHex() {
			until = m.Timeout
		}
	}
	if until == 0 {
		t.Fatal("the member list does not show the timeout")
	}
	if err := alice.app.GroupTimeout(ctx, id, bob.nodeHex(), 0); err != nil {
		t.Fatalf("lift: %v", err)
	}
	w.drain()
	if _, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "теперь можно"}); err != nil {
		t.Fatalf("after the timeout: %v", err)
	}
	// carol is removed, and bob is banned and cannot come back by a fresh invitation
	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), false); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), true); err != nil {
		t.Fatalf("ban: %v", err)
	}
	w.drain()
	if roles := memberRoles(t, alice, id); len(roles) != 1 {
		t.Fatalf("members left: %v", roles)
	}
	for _, n := range []*gNode{bob, carol} {
		if _, err := n.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "я ещё здесь"}); err == nil {
			t.Error("a removed member wrote")
		}
	}
	inv, _ := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour})
	_ = bob.app.ForgetGroup(id)
	_, _ = bob.app.JoinGroup(ctx, inv.Link)
	_, _ = carol.app.JoinGroup(ctx, inv.Link) // carol was only removed: she may come back
	w.drain()
	roles := memberRoles(t, alice, id)
	if _, in := roles[bob.nodeHex()]; in {
		t.Error("a banned member came back")
	}
	if _, in := roles[carol.nodeHex()]; !in {
		t.Error("a removed (not banned) member could not come back")
	}
}

func TestLeaveAndHandOver(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	if err := alice.app.LeaveGroup(ctx, id); !errors.Is(err, app.ErrOwnerStays) {
		t.Fatalf("the owner left: %v", err)
	}
	if err := carol.app.LeaveGroup(ctx, id); err != nil {
		t.Fatalf("leave: %v", err)
	}
	w.drain()
	if list, _ := carol.app.Groups(); len(list) != 0 {
		t.Fatalf("carol still lists the group: %+v", list)
	}
	if got := len(memberRoles(t, alice, id)); got != 2 {
		t.Fatalf("members after the leave: %d", got)
	}
	// ownership does not move: the owner stays and cannot leave while others are in
	if err := alice.app.GroupTransfer(ctx, id, bob.nodeHex()); !errors.Is(err, app.ErrNotSupported) {
		t.Fatalf("transfer: %v", err)
	}
	if err := alice.app.GroupSetRole(ctx, id, bob.nodeHex(), "owner"); err == nil {
		t.Fatal("the owner role was given")
	}
	w.drain()
	if roles := memberRoles(t, bob, id); roles[bob.nodeHex()] == "owner" || roles[alice.nodeHex()] != "owner" {
		t.Fatalf("after the refused transfer: %v", roles)
	}
	if err := alice.app.LeaveGroup(ctx, id); !errors.Is(err, app.ErrOwnerStays) {
		t.Fatalf("the owner leaves: %v", err)
	}
}

func TestOwnerAloneForgetsTheGroup(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	a := ns[0]
	ctx := context.Background()
	g, _ := a.app.CreateGroup(ctx, "Пустая", "", app.GroupPrivate)
	if err := a.app.ForgetGroup(g.ID); err != nil {
		t.Fatalf("forget: %v", err)
	}
	if list, _ := a.app.Groups(); len(list) != 0 {
		t.Fatalf("list %+v", list)
	}
	if chats, _ := a.app.Conversations(); len(chats) != 0 {
		t.Fatalf("chats %+v", chats)
	}
}

func TestModerationLogNamesTheActions(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, carol := ns[0], ns[2]
	ctx := context.Background()
	_ = alice.app.GroupSetRole(ctx, id, ns[1].nodeHex(), "admin")
	_ = alice.app.GroupRemove(ctx, id, carol.nodeHex(), false)
	w.drain()
	log, err := ns[1].app.GroupModerationLog(id)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, e := range log {
		have[e.Action] = true
	}
	for _, a := range []string{"roster", "join", "role", "remove"} {
		if !have[a] {
			t.Errorf("the log lacks %q: %+v", a, log)
		}
	}
}

func TestStrangersAndUnknownGroupsLookAlike(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, dave := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Секретная", "", app.GroupPrivate)
	w.drain()
	for _, id := range []string{g.ID, "fog_grp_unknown_00000000", "", "../x"} {
		if _, err := dave.app.ChatHistory(ctx, gref(id, ""), "", 10); !errors.Is(err, app.ErrNoChat) {
			t.Errorf("history of %q: %v", id, err)
		}
		if _, err := dave.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "x"}); !errors.Is(err, app.ErrNoChat) {
			t.Errorf("send to %q: %v", id, err)
		}
		if _, err := dave.app.GroupMembers(id); !errors.Is(err, app.ErrNoGroup) {
			t.Errorf("members of %q: %v", id, err)
		}
		if _, err := dave.app.GroupInfoOf(id); !errors.Is(err, app.ErrNoGroup) {
			t.Errorf("info of %q: %v", id, err)
		}
	}
}

func TestThreadsListAndTitles(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	root, err := alice.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "тема для обсуждения"})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := bob.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "согласен", Thread: root.ID}); err != nil {
		t.Fatalf("comment: %v", err)
	}
	w.drain()
	ths, err := alice.app.ChatThreads(ctx, gref(id, ""))
	if err != nil || len(ths) != 1 || ths[0].ID != root.ID {
		t.Fatalf("threads %+v, %v", ths, err)
	}
	if err := alice.app.ChatThreadTitle(ctx, gref(id, ""), root.ID, "Обсуждение"); err != nil {
		t.Fatalf("title: %v", err)
	}
	w.drain()
	ths, _ = bob.app.ChatThreads(ctx, gref(id, ""))
	if len(ths) != 1 || ths[0].ThreadTitle != "Обсуждение" {
		t.Fatalf("bob's threads %+v", ths)
	}
}

func TestInviteContactsHandsEachTheLink(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	for _, p := range []*gNode{bob, carol} {
		alice.befriend(t, p)
	}
	g, _ := alice.app.CreateGroup(ctx, "Свои", "", app.GroupPrivate)
	n, err := alice.app.GroupInviteContacts(ctx, g.ID, []string{bob.nodeHex(), carol.nodeHex(), "00"}, "")
	if err != nil || n != 2 {
		t.Fatalf("invited %d, %v", n, err)
	}
	w.drain()
	for _, p := range []*gNode{bob, carol} {
		page, err := p.app.ChatHistory(ctx, app.ChatRef{Kind: "dm", ID: alice.nodeHex()}, "", 10)
		if err != nil || len(page.Messages) != 1 {
			t.Fatalf("the invitation did not arrive: %+v, %v", page, err)
		}
		pv, err := p.app.InspectGroupInvite(page.Messages[0].Text)
		if err != nil || pv.Title != "Свои" {
			t.Fatalf("the message is not an invitation: %q: %+v, %v", page.Messages[0].Text, pv, err)
		}
	}
}

func TestChannelKindGivesReadersAReadOnlyRole(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, err := alice.app.CreateGroup(ctx, "Вести", "", app.GroupChannel)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := memberRoles(t, alice, g.ID)[bob.nodeHex()]; got != "subscriber" {
		t.Fatalf("a reader of a channel is %q", got)
	}
	if _, err := bob.app.ChatSend(ctx, gref(g.ID, ""), app.SendReq{Text: "комментарий"}); err == nil {
		t.Fatal("a reader wrote in a channel")
	}
}

func TestGroupCallsWithoutABookAreRefused(t *testing.T) {
	rg := newRig(t, app.ModePublic)
	if _, err := rg.a.CreateGroup(context.Background(), "x", "", app.GroupPrivate); !errors.Is(err, app.ErrGroupOff) {
		t.Fatalf("CreateGroup: %v", err)
	}
	if _, err := rg.a.Groups(); !errors.Is(err, app.ErrGroupOff) {
		t.Fatalf("Groups: %v", err)
	}
	if _, err := rg.a.JoinGroup(context.Background(), "x"); !errors.Is(err, app.ErrGroupOff) {
		t.Fatalf("JoinGroup: %v", err)
	}
}

func TestJoinMessageFromAnotherNodeChangesNothing(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, mallory := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	// mallory sends a request in bob's name: the sender is not the account named in it
	raw := `fogjoin2:{"v":1,"g":"` + g.ID + `","n":"` + inv.Nonce + `","p":"` + hex.EncodeToString(bob.pub[:]) + `"}`
	pm := &chatpb.PersonalMessageProto{Metadata: raw}
	if !alice.app.OnGroupMessage(ctx, mallory.node, pm) {
		t.Fatal("a join message must be taken, and ignored")
	}
	w.drain()
	if reqs, _ := alice.app.GroupJoinRequests(g.ID); len(reqs) != 0 {
		t.Fatalf("a forged request was kept: %+v", reqs)
	}
	// the same message from bob himself is kept
	alice.app.OnGroupMessage(ctx, bob.node, pm)
	if reqs, _ := alice.app.GroupJoinRequests(g.ID); len(reqs) != 1 {
		t.Fatalf("bob's request: %+v", reqs)
	}
	// text that is no join message is not taken
	if alice.app.OnGroupMessage(ctx, bob.node, &chatpb.PersonalMessageProto{Text: "привет"}) {
		t.Fatal("a chat message was taken as a join message")
	}
	// a message for a group that is not kept, and a huge one, are taken and ignored
	big := &chatpb.PersonalMessageProto{Metadata: "fogjoin2:" + string(make([]byte, 5000))}
	if !alice.app.OnGroupMessage(ctx, bob.node, big) {
		t.Fatal("a big join message must be taken")
	}
}

func TestGroupsSurviveARestart(t *testing.T) {
	w, ns, id := team(t, 2)
	alice := ns[0]
	book2, err := app.NewGroupBook(app.BookConfig{Pub: alice.pub, Sign: func(b []byte) ([]byte, error) { return ed25519.Sign(alice.priv, b), nil }, Store: alice.bookStore, Clock: w.clk})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := book2.Conv(convlog.GroupConv(id))
	if !ok || c.Group != id {
		t.Fatalf("a restarted book lost the group: %+v, %v", c, ok)
	}
	rg := newRig(t, app.ModePublic)
	a2, err := app.New(app.Config{Runtime: rg.rt, Links: rg.ln, Store: rg.kv, Clock: w.clk, Self: alice.node, Mode: app.ModePublic,
		Convs: alice.eng, Groups: book2})
	if err != nil {
		t.Fatal(err)
	}
	if ms, err := a2.GroupMembers(id); err != nil || len(ms) != 2 {
		t.Fatalf("members after the restart: %+v, %v", ms, err)
	}
}

type fakeVoice struct{ got [][2]string }

func (f *fakeVoice) Roster(group, channel string) []app.VoiceMember {
	f.got = append(f.got, [2]string{group, channel})
	return []app.VoiceMember{{Node: "n1", Muted: true}}
}

func TestVoiceRosterComesFromTheRuntimeOnly(t *testing.T) {
	w, ns, id := team(t, 2)
	alice := ns[0]
	ctx := context.Background()
	if _, err := alice.app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "talk", Name: "Разговоры", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := alice.app.GroupVoice(id, "talk"); !errors.Is(err, app.ErrNoVoice) {
		t.Fatalf("no roster wired: %v", err)
	}
	v := &fakeVoice{}
	rg := newRig(t, app.ModePublic)
	a2, err := app.New(app.Config{Runtime: rg.rt, Links: rg.ln, Store: rg.kv, Clock: w.clk, Self: alice.node, Mode: app.ModePublic,
		Convs: alice.eng, Groups: alice.book, Voice: v})
	if err != nil {
		t.Fatal(err)
	}
	got, err := a2.GroupVoice(id, "talk")
	if err != nil || len(got) != 1 || got[0].Node != "n1" || len(v.got) != 1 || v.got[0] != [2]string{id, "talk"} {
		t.Fatalf("roster %+v, %v, asked %v", got, err, v.got)
	}
	// a text channel and an unknown one are no voice rooms
	for _, ch := range []string{"", "nope"} {
		if _, err := a2.GroupVoice(id, ch); !errors.Is(err, app.ErrNoGroup) {
			t.Errorf("room %q: %v", ch, err)
		}
	}
	if _, err := a2.GroupVoice("fog_grp_x", "talk"); !errors.Is(err, app.ErrNoGroup) {
		t.Errorf("unknown group: %v", err)
	}
	// the roster never enters the log
	if page, _ := alice.app.ChatHistory(ctx, gref(id, "talk"), "", 10); len(page.Messages) != 0 {
		t.Errorf("the room's log holds %d messages", len(page.Messages))
	}
}

func letters(w *gWorld, n *gNode) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.toNode[n.node]
}

func TestRemovedIssuerIsNotAMemberAnyMore(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	i1, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if _, err := bob.app.JoinGroup(ctx, i1.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	i2, err := bob.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatalf("a member's invitation: %v", err)
	}
	if _, err := carol.app.JoinGroup(ctx, i2.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if len(memberRoles(t, carol, g.ID)) != 3 {
		t.Fatal("carol is not in")
	}
	if err := alice.app.GroupRemove(ctx, g.ID, bob.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, m := range carol.book.Members(convlog.Group(g.ID)) {
		if m == bob.pub {
			t.Fatal("the member list names the removed one who let carol in")
		}
	}
}

func TestRepeatedJoinMessagesSendTheHistoryOnce(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	for i := 0; i < 20; i++ {
		if _, err := alice.app.ChatSend(ctx, gref(g.ID, ""), app.SendReq{Text: "сообщение"}); err != nil {
			t.Fatal(err)
		}
	}
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	pm := &chatpb.PersonalMessageProto{Metadata: `fogjoin2:{"v":1,"g":"` + g.ID + `","n":"` + inv.Nonce + `","p":"` + hex.EncodeToString(bob.pub[:]) + `"}`}
	base := letters(w, bob)
	alice.app.OnGroupMessage(ctx, bob.node, pm)
	first := letters(w, bob) - base
	if first == 0 {
		t.Fatal("the first request got no history")
	}
	for i := 0; i < 29; i++ {
		alice.app.OnGroupMessage(ctx, bob.node, pm)
	}
	if got := letters(w, bob) - base; got != first {
		t.Fatalf("30 requests brought %d letters, the first one %d", got, first)
	}
	w.clk.off.Store(int64(11 * time.Minute))
	alice.app.OnGroupMessage(ctx, bob.node, pm)
	if got := letters(w, bob) - base; got <= first {
		t.Fatal("after the pause a new request got nothing")
	}
}

func TestWaitingEntriesExpire(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	ask, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 20 * 24 * time.Hour, Approval: true})
	gone, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 20 * 24 * time.Hour})
	_ = alice.app.GroupInviteRevoke(ctx, g.ID, gone.Nonce)
	w.drain()
	if _, err := bob.app.JoinGroup(ctx, ask.Link); err != nil {
		t.Fatal(err)
	}
	if _, err := carol.app.JoinGroup(ctx, gone.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if reqs, _ := alice.app.GroupJoinRequests(g.ID); len(reqs) != 1 {
		t.Fatalf("requests: %+v", reqs)
	}
	w.clk.off.Store(int64(8 * 24 * time.Hour))
	if reqs, _ := alice.app.GroupJoinRequests(g.ID); len(reqs) != 0 {
		t.Fatalf("a week-old request is still waiting: %+v", reqs)
	}
	if err := alice.app.GroupJoinDecide(ctx, g.ID, bob.nodeHex(), true); !errors.Is(err, app.ErrRequest) {
		t.Fatalf("deciding on an expired request: %v", err)
	}
	// the newcomer's own entry says the wait is over, and goes a week past the deadline
	if list, _ := carol.app.Groups(); len(list) != 1 || !list[0].PendingExpired {
		t.Fatalf("a day past the deadline: %+v, want the group, its wait over", list)
	}
	w.clk.off.Store(int64(14 * 24 * time.Hour))
	if list, _ := carol.app.Groups(); len(list) != 0 {
		t.Fatalf("a pending group that nobody answered is still listed: %+v", list)
	}
}

// One app does both: group events go to the members, and file transfers go to the subscribers of
// transfer events (the two used the name emit before they were merged).
func TestGroupEventsAndTransferEventsInOneApp(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	alice.befriend(t, bob)
	fw := newWorld()
	a2, err := app.New(app.Config{
		Runtime: alice.rig.rt, Links: alice.rig.ln, Store: alice.rig.kv, Clock: w.clk, Self: alice.node, Mode: app.ModePublic,
		Convs: alice.eng, Groups: alice.book, Chat: &gPort{w: w, self: alice.node},
		Files: &holder{}, FileNet: &fakeFiles{w: fw, self: alice.node}, FileDir: t.TempDir(),
		FileFree: func(string) (uint64, error) { return 1 << 40, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = a2.Stop(context.Background())
		ts, _ := a2.ListFileTransfers("")
		for _, tr := range ts {
			_ = a2.CancelFile(tr.ID)
		}
	})
	var mu sync.Mutex
	var seen []app.Transfer
	stop := a2.OnFileTransfer(func(tr app.Transfer) { mu.Lock(); seen = append(seen, tr); mu.Unlock() })
	defer stop()

	// a group event reaches the other member
	if err := a2.GroupTimeout(ctx, id, bob.nodeHex(), 5); err != nil {
		t.Fatalf("group event: %v", err)
	}
	w.drain()
	ms, _ := bob.app.GroupMembers(id)
	var until int64
	for _, m := range ms {
		if m.Node == bob.nodeHex() {
			until = m.Timeout
		}
	}
	if until == 0 {
		t.Fatal("the group event did not reach bob")
	}
	// a transfer event reaches the subscriber
	p := filepath.Join(t.TempDir(), "f.bin")
	if err := os.WriteFile(p, []byte("данные"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a2.SendFile(ctx, bob.nodeHex(), p); err != nil {
		t.Fatalf("SendFile: %v", err)
	}
	mu.Lock()
	n := len(seen)
	mu.Unlock()
	if n == 0 {
		t.Fatal("no transfer event")
	}
}

// ---- joining by link: who lets in, how long the newcomer waits ------------------------------------------------

// joinLettersTo drops the join messages sent to n; everything else arrives.
func joinLettersTo(n *gNode) func(gLetter) bool {
	return func(l gLetter) bool { return l.to == n.node && strings.HasPrefix(l.pm.GetMetadata(), "fogjoin2:") }
}

// joinsSent counts the join messages n has sent.
func (w *gWorld) joinsSent(n *gNode) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := 0
	for _, l := range w.sentLog {
		if l.from == n.node && strings.HasPrefix(l.pm.GetMetadata(), "fogjoin2:") {
			c++
		}
	}
	return c
}

func (w *gWorld) received(node [32]byte) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.toNode[node]
}

func strangerKey(t *testing.T) [32]byte {
	t.Helper()
	p, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var pub [32]byte
	copy(pub[:], p)
	return pub
}

// askAs hands alice the join message of the account pub.
func askAs(t *testing.T, alice *gNode, group, nonce string, pub [32]byte) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"v": 1, "g": group, "n": nonce, "p": hex.EncodeToString(pub[:])})
	if err != nil {
		t.Fatal(err)
	}
	if !alice.app.OnGroupMessage(context.Background(), convsync.NodeOf(pub), &chatpb.PersonalMessageProto{Metadata: "fogjoin2:" + string(raw)}) {
		t.Fatal("a join message must be taken")
	}
}

func TestApprovalInviteNeedsTheRightToLetIn(t *testing.T) {
	_, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if _, err := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: true}); !errors.Is(err, app.ErrNoRight) {
		t.Errorf("a member who cannot let in made an approval invite: %v", err)
	}
	if _, err := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour}); err != nil {
		t.Errorf("a member still makes a plain invite: %v", err)
	}
	if _, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: true}); err != nil {
		t.Errorf("the owner makes an approval invite: %v", err)
	}
	// the log lets anybody join an open group or a channel by themselves: approval would be no border
	for _, kind := range []string{app.GroupOpen, app.GroupChannel} {
		g, err := alice.app.CreateGroup(ctx, "Открытая "+kind, "", kind)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true}); !errors.Is(err, app.ErrRequest) {
			t.Errorf("%s: approval invite: %v, want ErrRequest", kind, err)
		}
	}
}

func TestPendingGroupShowsItsDeadline(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	for _, c := range []struct {
		name string
		ttl  time.Duration
		want time.Time // the sooner of a week from now and the term of the link
	}{
		{"the week", 30 * 24 * time.Hour, testNow.Add(7 * 24 * time.Hour)},
		{"the term of the link", time.Hour, testNow.Add(time.Hour)},
	} {
		g, _ := alice.app.CreateGroup(ctx, c.name, "", app.GroupPrivate)
		inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: c.ttl, Approval: true})
		if err != nil {
			t.Fatal(err)
		}
		info, err := bob.app.JoinGroup(ctx, inv.Link)
		if err != nil || !info.Pending || info.PendingUntil != c.want.Unix() {
			t.Errorf("%s: %+v, %v; want PendingUntil %d", c.name, info, err, c.want.Unix())
		}
		if again, err := bob.app.GroupInfoOf(g.ID); err != nil || again.PendingUntil != c.want.Unix() {
			t.Errorf("%s: GroupInfoOf %+v, %v", c.name, again, err)
		}
		if own, _ := alice.app.GroupInfoOf(g.ID); own.PendingUntil != 0 {
			t.Errorf("a member waits for nothing: %+v", own)
		}
	}
	// let in: nothing to wait for any more
	g, _ := alice.app.CreateGroup(ctx, "Открытая ссылка", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got, _ := bob.app.GroupInfoOf(g.ID); got.Pending || got.PendingUntil != 0 {
		t.Errorf("after the admission: %+v", got)
	}
}

func TestPendingGroupHistoryIsEmptyNotMissing(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	page, err := bob.app.ChatHistory(ctx, gref(g.ID, ""), "", 20)
	if !errors.Is(err, app.ErrPendingAdmission) || len(page.Messages) != 0 {
		t.Errorf("history of a pending group: %+v, %v", page, err)
	}
	pins, err := bob.app.ChatPins(ctx, gref(g.ID, ""))
	if !errors.Is(err, app.ErrPendingAdmission) || len(pins) != 0 {
		t.Errorf("pins of a pending group: %+v, %v", pins, err)
	}
	if _, err := bob.app.ChatHistory(ctx, gref("fog_grp_000000000000_00000000", ""), "", 20); !errors.Is(err, app.ErrNoChat) {
		t.Errorf("a group that is not kept: %v", err)
	}
	// a removed member waits for nothing: the chat is gone, as before
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := bob.app.ChatHistory(ctx, gref(id, ""), "", 20); !errors.Is(err, app.ErrNoChat) {
		t.Errorf("the history of a group we were removed from: %v", err)
	}
}

func TestJoinIsAskedAgainWhileWaiting(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour, Approval: true})
	w.drop = joinLettersTo(alice)
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := w.joinsSent(bob); got != 1 {
		t.Fatalf("the creator is the maker of the link: %d join messages, want 1", got)
	}
	if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != 1 {
		t.Errorf("asked again within a minute: %d groups, %d messages", n, w.joinsSent(bob))
	}
	w.clk.off.Store(int64(31 * time.Minute))
	if n := bob.app.RetryPendingJoins(ctx); n != 1 || w.joinsSent(bob) != 2 {
		t.Errorf("after half an hour: %d groups, %d messages, want 1 and 2", n, w.joinsSent(bob))
	}
	if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != 2 {
		t.Errorf("a second press at once: %d groups, %d messages", n, w.joinsSent(bob))
	}
	// the request arrives once the way is open
	w.drop = nil
	w.clk.off.Store(int64(33 * time.Minute))
	bob.app.RetryPendingJoins(ctx)
	w.drain()
	if reqs, err := alice.app.GroupJoinRequests(g.ID); err != nil || len(reqs) != 1 || reqs[0].Node != bob.nodeHex() {
		t.Errorf("requests %+v, %v", reqs, err)
	}
	// past the term of the link: nothing is sent any more
	sent := w.joinsSent(bob)
	w.clk.off.Store(int64(25 * time.Hour))
	if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != sent {
		t.Errorf("after the term: %d groups, %d messages, want none", n, w.joinsSent(bob)-sent)
	}
}

func TestOnlyAPendingGroupIsAskedAgain(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По ссылке", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 48 * time.Hour})
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if info, _ := bob.app.GroupInfoOf(g.ID); info.Pending {
		t.Fatalf("bob is not in: %+v", info)
	}
	sent := w.joinsSent(bob)
	w.clk.off.Store(int64(31 * time.Minute))
	if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != sent {
		t.Errorf("a member is not asking: %d groups, %d messages", n, w.joinsSent(bob)-sent)
	}
	// removed (not banned): the link is still good, and a repeat would let the member back in by itself
	if err := alice.app.GroupRemove(ctx, g.ID, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Store(int64(62 * time.Minute))
	if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != sent {
		t.Errorf("a removed member asks again: %d groups, %d messages", n, w.joinsSent(bob)-sent)
	}
}

func TestStartAsksPendingGroupsAgain(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour, Approval: true})
	w.drop = joinLettersTo(alice)
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Store(int64(2 * time.Minute))
	if err := bob.app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bob.app.Stop(ctx) })
	deadline := time.Now().Add(5 * time.Second)
	for w.joinsSent(bob) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := w.joinsSent(bob); got != 2 {
		t.Fatalf("after the start: %d join messages, want 2", got)
	}
}

// adminTeam is alice's private group with bob in it as an admin.
func adminTeam(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	w, ns := newGroupWorld(t, n)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "Закрытая", "", app.GroupPrivate)
	first, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if _, err := bob.app.JoinGroup(ctx, first.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.GroupSetRole(ctx, g.ID, bob.nodeHex(), "admin"); err != nil {
		t.Fatal(err)
	}
	w.drain()
	return w, ns, g.ID
}

// joinsSentTo counts the join messages from has sent to to.
func (w *gWorld) joinsSentTo(from, to *gNode) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	c := 0
	for _, l := range w.sentLog {
		if l.from == from.node && l.to == to.node && strings.HasPrefix(l.pm.GetMetadata(), "fogjoin2:") {
			c++
		}
	}
	return c
}

// An approval link: its nonce lets nobody in by itself, so the creator, who may be the one to decide, is
// asked too.
func TestJoinAlsoAsksTheCreator(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	ask, err := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: true})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.drop = joinLettersTo(bob) // the maker of the link does not hear
	if _, err := carol.app.JoinGroup(ctx, ask.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := w.joinsSentTo(carol, alice); got != 1 {
		t.Errorf("%d join messages to the creator, want 1", got)
	}
	if reqs, err := alice.app.GroupJoinRequests(id); err != nil || len(reqs) != 1 || reqs[0].Node != carol.nodeHex() {
		t.Errorf("the creator has no request: %+v, %v", reqs, err)
	}
}

// A link without approval lets in whoever holds its nonce. The creator, who may have been removed since,
// is not told it: only the maker of the link is asked, at once and on every repeat.
func TestAnOpenLinkAsksItsMakerOnly(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, dave := ns[0], ns[1], ns[2]
	ctx := context.Background()
	open, err := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.drop = joinLettersTo(bob)
	if _, err := dave.app.JoinGroup(ctx, open.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Store(int64(31 * time.Minute))
	dave.app.RetryPendingJoins(ctx)
	w.drain()
	if toMaker, toCreator := w.joinsSentTo(dave, bob), w.joinsSentTo(dave, alice); toMaker != 2 || toCreator != 0 {
		t.Errorf("join messages: %d to the maker, %d to the creator, want 2 and 0", toMaker, toCreator)
	}
}

func TestRequestGoesWhenSomebodyElseLetsIn(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	ask, _ := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: true})
	w.drain()
	if _, err := carol.app.JoinGroup(ctx, ask.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, n := range []*gNode{alice, bob} {
		if reqs, err := n.app.GroupJoinRequests(id); err != nil || len(reqs) != 1 {
			t.Fatalf("both may let in, both have the request: %+v, %v", reqs, err)
		}
	}
	if err := bob.app.GroupJoinDecide(ctx, id, carol.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if reqs, err := alice.app.GroupJoinRequests(id); err != nil || len(reqs) != 0 {
		t.Errorf("the request of a member stays on the other desk: %+v, %v", reqs, err)
	}
}

func TestDeclinedRequestDoesNotComeBack(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour, Approval: true})
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := alice.app.GroupJoinDecide(ctx, g.ID, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	// the newcomer is told nothing, so the request is repeated: it must not come back to the desk
	w.clk.off.Store(int64(31 * time.Minute))
	if n := bob.app.RetryPendingJoins(ctx); n != 1 {
		t.Fatalf("the newcomer asks again: %d", n)
	}
	w.drain()
	if reqs, err := alice.app.GroupJoinRequests(g.ID); err != nil || len(reqs) != 0 {
		t.Errorf("a declined request is back: %+v, %v", reqs, err)
	}
	// another invitation is another request
	inv2, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour, Approval: true})
	w.drain()
	if _, err := bob.app.JoinGroup(ctx, inv2.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if reqs, err := alice.app.GroupJoinRequests(g.ID); err != nil || len(reqs) != 1 {
		t.Errorf("a request by a new invitation: %+v, %v", reqs, err)
	}
}

func TestHandOversAreBoundedPerGroup(t *testing.T) {
	w, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По ссылке", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	ask := func(pubs [][32]byte) (served int) {
		for _, pub := range pubs {
			askAs(t, alice, g.ID, inv.Nonce, pub)
		}
		for _, pub := range pubs {
			if w.received(convsync.NodeOf(pub)) > 0 {
				served++
			}
		}
		return served
	}
	strangers := func(n int) (out [][32]byte) {
		for i := 0; i < n; i++ {
			out = append(out, strangerKey(t))
		}
		return out
	}
	first := strangers(2 * joinBurst)
	if got := ask(first); got != joinBurst {
		t.Fatalf("%d of 60 newcomers were handed the history at once, want 30", got)
	}
	// a minute later there is room again: for those who wait, in the order they came
	w.clk.off.Store(int64(time.Minute))
	if got := ask(first[len(first)-1:]); got != 0 {
		t.Error("a repeated request went ahead of those who came before")
	}
	if got := ask(first); got != joinBurst+10 {
		t.Errorf("%d of 60 served after a minute, want 40", got)
	}
	if got := ask(strangers(20)); got != 0 {
		t.Errorf("%d later newcomers went ahead of those who wait", got)
	}
}

func TestRequestsOfOneInviteCannotFillTheGroup(t *testing.T) {
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	a, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true, Label: "a"})
	b, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true, Label: "b"})
	for i := 0; i < 200; i++ {
		askAs(t, alice, g.ID, a.Nonce, strangerKey(t))
	}
	askAs(t, alice, g.ID, b.Nonce, strangerKey(t))
	reqs, err := alice.app.GroupJoinRequests(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, r := range reqs {
		count[r.Invite]++
	}
	if count["a"] != 20 || count["b"] != 1 {
		t.Errorf("requests by invitation: %v, want a=20 b=1", count)
	}
}

// The outbox of chat/2 repeats the delivery of a message by itself and keeps it for a week: while the join
// message waits there, another copy is only another letter in a bounded queue.
func TestAJoinMessageStillQueuedIsNotSentAgain(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour, Approval: true})
	at := func(st chat.State) {
		w.mu.Lock()
		w.outbox = func([16]byte) (chat.State, bool) { return st, true }
		w.mu.Unlock()
	}
	at(chat.StateWaiting)
	w.drop = joinLettersTo(alice)
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	for i, st := range []chat.State{chat.StateWaiting, chat.StateMailbox, chat.StateStale} {
		at(st)
		w.clk.off.Store(int64(time.Duration(i+1) * 31 * time.Minute))
		if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != 1 {
			t.Errorf("state %d: %d groups asked, %d messages, want the one that waits", st, n, w.joinsSent(bob))
		}
	}
	// the same link taken again is the same message
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	if got := w.joinsSent(bob); got != 1 {
		t.Errorf("the same link again: %d messages, want 1", got)
	}
	// another invitation is another message
	inv2, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: 24 * time.Hour, Approval: true})
	if _, err := bob.app.JoinGroup(ctx, inv2.Link); err != nil {
		t.Fatal(err)
	}
	if got := w.joinsSent(bob); got != 2 {
		t.Errorf("another link: %d messages, want 2", got)
	}
	// once it has arrived (and was not answered), it is asked again
	at(chat.StateDelivered)
	w.clk.off.Store(int64(3 * time.Hour))
	if n := bob.app.RetryPendingJoins(ctx); n != 1 || w.joinsSent(bob) != 3 {
		t.Errorf("after the delivery: %d groups, %d messages, want 1 and 3", n, w.joinsSent(bob))
	}
}

// slowScanKV widens the window between counting the requests and writing one.
type slowScanKV struct{ store.KV }

func (k slowScanKV) Scan(prefix []byte, limit int) ([]store.Entry, error) {
	out, err := k.KV.Scan(prefix, limit)
	time.Sleep(5 * time.Millisecond)
	return out, err
}

// Join messages come in on many streams at once: the limit of one invitation holds then too.
func TestRequestLimitHoldsForMessagesAtOnce(t *testing.T) {
	groupWorldConfig = func(c *app.Config) { c.Store = slowScanKV{c.Store} }
	t.Cleanup(func() { groupWorldConfig = nil })
	_, ns := newGroupWorld(t, 1)
	alice := ns[0]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	var wg sync.WaitGroup
	for i := 0; i < 60; i++ {
		pub := strangerKey(t)
		raw, err := json.Marshal(map[string]any{"v": 1, "g": g.ID, "n": inv.Nonce, "p": hex.EncodeToString(pub[:])})
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			alice.app.OnGroupMessage(ctx, convsync.NodeOf(pub), &chatpb.PersonalMessageProto{Metadata: "fogjoin2:" + string(raw)})
		}()
	}
	wg.Wait()
	if reqs, err := alice.app.GroupJoinRequests(g.ID); err != nil || len(reqs) != 20 {
		t.Errorf("%d requests wait on one invitation (%v), want 20", len(reqs), err)
	}
}

// Two who may let in hold the same request. One lets the newcomer in and later removes them, and the other
// never looked in between: the old request must not be there to bring them back.
func TestRequestGoesWithTheMemberItAskedFor(t *testing.T) {
	w, ns, id := adminTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	ask, _ := bob.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: time.Hour, Approval: true})
	w.drain()
	if _, err := carol.app.JoinGroup(ctx, ask.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := bob.app.GroupJoinDecide(ctx, id, carol.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := bob.app.GroupRemove(ctx, id, carol.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if reqs, err := alice.app.GroupJoinRequests(id); err != nil || len(reqs) != 0 {
		t.Errorf("the request of a member who was let in and removed: %+v, %v", reqs, err)
	}
}

// A member whose copy of the log was lost takes a newer open link: the history brings their own old join
// back, so they are in without writing a new one. When they are then removed (not banned) the link is
// still open, and nothing but a person may take it again.
func TestARemovedMemberDoesNotJoinAgainByItself(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	again, err := alice.app.GroupInviteCreate(ctx, id, app.InviteSpec{TTL: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := bob.eng.Log().Drop(convlog.Group(id)); err != nil {
		t.Fatal(err)
	}
	w.clk.off.Store(int64(11 * time.Minute)) // the history may be handed to bob again
	if _, err := bob.app.JoinGroup(ctx, again.Link); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if info, err := bob.app.GroupInfoOf(id); err != nil || info.Pending {
		t.Fatalf("bob is not back from the history: %+v, %v", info, err)
	}
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if roles := memberRoles(t, alice, id); len(roles) != 1 {
		t.Errorf("the removed member came back by itself: %v", roles)
	}
}

// Past its deadline a wait is over: nothing is repeated, and the group says so instead of "waiting".
func TestAnExpiredWaitReadsAsExpired(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	w.drop = joinLettersTo(alice)
	info, err := bob.app.JoinGroup(ctx, inv.Link)
	if err != nil || !info.Pending || info.PendingExpired {
		t.Fatalf("a fresh wait: %+v, %v", info, err)
	}
	w.clk.off.Store(int64(time.Hour)) // the deadline itself
	got, err := bob.app.GroupInfoOf(g.ID)
	if err != nil || !got.Pending || !got.PendingExpired || got.PendingUntil != info.PendingUntil {
		t.Errorf("GroupInfoOf after the deadline: %+v, %v", got, err)
	}
	if list, err := bob.app.Groups(); err != nil || len(list) != 1 || !list[0].PendingExpired {
		t.Errorf("Groups after the deadline: %+v, %v", list, err)
	}
	page, err := bob.app.ChatHistory(ctx, gref(g.ID, ""), "", 20)
	if !errors.Is(err, app.ErrAdmissionExpired) || errors.Is(err, app.ErrPendingAdmission) || len(page.Messages) != 0 {
		t.Errorf("history after the deadline: %+v, %v", page, err)
	}
	if pins, err := bob.app.ChatPins(ctx, gref(g.ID, "")); !errors.Is(err, app.ErrAdmissionExpired) || len(pins) != 0 {
		t.Errorf("pins after the deadline: %+v, %v", pins, err)
	}
	if n := bob.app.RetryPendingJoins(ctx); n != 0 || w.joinsSent(bob) != 1 {
		t.Errorf("asked after the deadline: %d groups, %d messages", n, w.joinsSent(bob))
	}
	if own, _ := alice.app.GroupInfoOf(g.ID); own.PendingExpired {
		t.Errorf("a member waits for nothing: %+v", own)
	}
}

// A wait that is over stays in the list, saying so, for a week past its deadline: whatever the term of
// the link, the person sees that nobody answered before the group goes. Only the person removes it sooner.
func TestAnExpiredWaitStaysForAWeekPastItsDeadline(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		name     string
		ttl      time.Duration
		deadline time.Duration // after joining
	}{
		{"a link longer than the wait", 8 * day, 7 * day},
		{"a link shorter than the wait", time.Hour, time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, ns := newGroupWorld(t, 2)
			alice, bob := ns[0], ns[1]
			ctx := context.Background()
			g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
			inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: c.ttl, Approval: true})
			if err != nil {
				t.Fatal(err)
			}
			w.drop = joinLettersTo(alice)
			if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
				t.Fatal(err)
			}
			for _, at := range []time.Duration{c.deadline, c.deadline + 7*day - time.Second} {
				w.clk.off.Store(int64(at))
				list, err := bob.app.Groups()
				if err != nil || len(list) != 1 || !list[0].Pending || !list[0].PendingExpired {
					t.Fatalf("%v after joining: %+v, %v; want the group, its wait over", at, list, err)
				}
				if _, err := bob.app.ChatHistory(ctx, gref(g.ID, ""), "", 20); !errors.Is(err, app.ErrAdmissionExpired) {
					t.Errorf("%v after joining, history: %v, want ErrAdmissionExpired", at, err)
				}
			}
			w.clk.off.Store(int64(c.deadline + 7*day))
			if list, err := bob.app.Groups(); err != nil || len(list) != 0 {
				t.Errorf("a week past the deadline: %+v, %v; want nothing", list, err)
			}
			if _, err := bob.app.ChatHistory(ctx, gref(g.ID, ""), "", 20); !errors.Is(err, app.ErrNoChat) {
				t.Errorf("history of a group that went: %v", err)
			}
		})
	}
}

func TestTheUserRemovesAnExpiredWaitSooner(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	g, _ := alice.app.CreateGroup(ctx, "По заявкам", "", app.GroupPrivate)
	inv, _ := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour, Approval: true})
	w.drop = joinLettersTo(alice)
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatal(err)
	}
	w.clk.off.Store(int64(2 * time.Hour))
	if err := bob.app.ForgetGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := bob.app.Groups(); err != nil || len(list) != 0 {
		t.Errorf("after the removal: %+v, %v", list, err)
	}
}
