package app_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// E29-PRIVACY-GATE-1: "only contacts may write" holds in v2, and message requests are bounded.

func gatePost(t *testing.T, w *gWorld, n *gNode, ref app.ChatRef, text, meta string) {
	t.Helper()
	if _, err := n.app.ChatSend(context.Background(), ref, app.SendReq{Text: text, Metadata: meta}); err != nil {
		t.Fatalf("ChatSend: %v", err)
	}
	w.drain()
}

// gateHas fails unless the chat holds a message with the text.
func gateHas(t *testing.T, n *gNode, ref app.ChatRef, text string) {
	t.Helper()
	p, err := n.app.ChatHistory(context.Background(), ref, "", 50)
	if err != nil {
		t.Fatalf("ChatHistory: %v", err)
	}
	for _, m := range p.Messages {
		if m.Text == text {
			return
		}
	}
	t.Fatalf("no message %q", text)
}

func contactsOnly(n *gNode) { n.app.SetMessagePolicy(func() string { return app.WritersContacts }) }

// outsider is an account the node has never heard of; its events are built by hand.
type outsider struct {
	pub  [32]byte
	priv ed25519.PrivateKey
	node [32]byte
}

func newOutsider(t *testing.T, w *gWorld) *outsider {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	o := &outsider{priv: priv}
	copy(o.pub[:], pub)
	o.node = convsync.NodeOf(o.pub)
	w.pubs[o.node] = o.pub
	return o
}

func (o *outsider) conv(to *gNode) convlog.Conv {
	return convlog.DM(types.PeerPubKeyToID(types.PeerPublicKey(to.pub)), types.PeerPubKeyToID(types.PeerPublicKey(o.pub)))
}

func (o *outsider) event(t *testing.T, to *gNode, seq uint64, ts int64) []byte {
	t.Helper()
	body, err := proto.Marshal(&convlog.MsgBody{Text: fmt.Sprintf("письмо %d", seq)})
	if err != nil {
		t.Fatal(err)
	}
	cid := o.conv(to).ID
	e := &convlog.Event{Conv: cid[:], Author: o.pub[:], Seq: seq, Lamport: seq, TsMs: ts, Kind: convlog.KindMsg, Body: body}
	if err := convlog.Sign(e, func(m []byte) ([]byte, error) { return ed25519.Sign(o.priv, m), nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := convlog.Encode(e)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (o *outsider) write(t *testing.T, to *gNode, seq uint64, ts int64) {
	t.Helper()
	to.app.OnIncoming(context.Background(), o.node, &chatpb.PersonalMessageProto{ConvEvent: o.event(t, to, seq, ts)})
}

func (o *outsider) page(t *testing.T, to *gNode, from, n uint64, ts int64) {
	t.Helper()
	var evs [][]byte
	for s := from; s < from+n; s++ {
		evs = append(evs, o.event(t, to, s, ts+int64(s)))
	}
	cid := o.conv(to).ID
	b, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_Events{Events: &convlog.Events{Conv: cid[:], Events: evs}}})
	if err != nil {
		t.Fatal(err)
	}
	to.app.OnIncoming(context.Background(), o.node, &chatpb.PersonalMessageProto{ConvSync: b})
}

func (o *outsider) hex() string { return fmt.Sprintf("%x", o.node[:]) }

func requests(t *testing.T, n *gNode) map[string]app.ConvEntry {
	t.Helper()
	l, err := n.app.Requests()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]app.ConvEntry{}
	for _, e := range l {
		out[e.Ref.ID] = e
	}
	return out
}

func dmOf(n [32]byte) app.ChatRef { return app.ChatRef{Kind: "dm", ID: fmt.Sprintf("%x", n[:])} }

func sentTo(w *gWorld, from, to [32]byte) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, l := range w.sentLog {
		if l.from == from && l.to == to {
			n++
		}
	}
	return n
}

func TestContactsOnlyTakesNoMessageOfAStrangerAndAnswersNothing(t *testing.T) {
	w, ns, id := team(t, 3)
	bob, carol := ns[1], ns[2]
	ctx := context.Background()
	contactsOnly(bob)
	carol.befriend(t, bob)
	gatePost(t, w, carol, dmOf(bob.node), "пусти", "")
	if got := requests(t, bob); len(got) != 0 {
		t.Fatalf("a request of a stranger: %+v", got)
	}
	o := newOutsider(t, w)
	o.write(t, bob, 1, 1000)
	o.page(t, bob, 1, 3, 1000)
	cid := o.conv(bob).ID
	hello, err := convlog.EncodeSync(&convlog.Sync{M: &convlog.Sync_Hello{Hello: &convlog.Hello{
		Items: []*convlog.HelloItem{{Conv: cid[:], Digest: bytes.Repeat([]byte{7}, 16)}}}}})
	if err != nil {
		t.Fatal(err)
	}
	bob.app.OnIncoming(ctx, o.node, &chatpb.PersonalMessageProto{ConvSync: hello})
	w.drain()
	if got := requests(t, bob); len(got) != 0 {
		t.Fatalf("an outsider made a request: %+v", got)
	}
	if n := bob.eng.Log().AuthorSeq(o.conv(bob), o.conv(bob).Peer); n != 0 {
		t.Fatalf("%d events of an outsider are in the log", n)
	}
	if n := sentTo(w, bob.node, o.node); n != 0 {
		t.Fatalf("%d letters went to the outsider", n)
	}
	// the space the two share is not touched
	gatePost(t, w, carol, gref(id, ""), "в пространстве", "")
	gateHas(t, bob, gref(id, ""), "в пространстве")
}

func TestContactsOnlyLetsContactsAndAnsweredChatsThrough(t *testing.T) {
	w, ns, _ := team(t, 3)
	bob, carol, alice := ns[1], ns[2], ns[0]
	ctx := context.Background()
	contactsOnly(bob)
	bob.befriend(t, carol)
	carol.befriend(t, bob)
	gatePost(t, w, carol, dmOf(bob.node), "от контакта", "")
	gateHas(t, bob, dmOf(carol.node), "от контакта")

	// bob wrote first, then removed the contact: the chat holds own events and the answer comes
	bob.befriend(t, alice)
	alice.befriend(t, bob)
	gatePost(t, w, bob, dmOf(alice.node), "пиши", "")
	if err := bob.app.DeleteContact(alice.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if _, err := alice.app.ChatSend(ctx, dmOf(bob.node), app.SendReq{Text: "ответ"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	gateHas(t, bob, dmOf(alice.node), "ответ")
}

func TestContactsOnlyKeepsJoiningByLinkAndTheRequestsThatWereThere(t *testing.T) {
	w, ns := newGroupWorld(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	old := newOutsider(t, w)
	old.write(t, alice, 1, 1000)
	contactsOnly(alice)
	if len(requests(t, alice)) != 1 {
		t.Fatal("the request that was there is gone")
	}
	g, err := alice.app.CreateGroup(ctx, "Клуб", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := alice.app.GroupInviteCreate(ctx, g.ID, app.InviteSpec{TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bob.app.JoinGroup(ctx, inv.Link); err != nil {
		t.Fatalf("JoinGroup: %v", err)
	}
	w.drain()
	if _, ok := memberRoles(t, alice, g.ID)[bob.nodeHex()]; !ok {
		t.Fatal("a stranger could not join by the link")
	}
}

func TestAllowingContactFromSpacesLetsAMemberWrite(t *testing.T) {
	w, ns, _ := team(t, 3)
	bob, carol := ns[1], ns[2]
	contactsOnly(bob)
	if err := bob.app.SetAllowContactFromSpaces(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	carol.befriend(t, bob)
	gatePost(t, w, carol, dmOf(bob.node), "из пространства", "")
	if _, ok := requests(t, bob)[carol.nodeHex()]; !ok {
		t.Fatal("a member of a space the person allowed was not heard")
	}
}

func TestTheHundredAndFirstRequestPushesOutTheOldestAndNeverAnAnsweredChat(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob, alice := ns[1], ns[0]
	// a chat with own events, older than every request, of somebody who is no contact any more
	bob.befriend(t, alice)
	alice.befriend(t, bob)
	gatePost(t, w, bob, dmOf(alice.node), "своё", "")
	w.drain()
	gatePost(t, w, alice, dmOf(bob.node), "ответ", "") // both have written: only the own events keep it
	w.drain()
	if err := bob.app.DeleteContact(alice.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	var all []*outsider
	base := w.clk.Now().UnixMilli()
	for i := 0; i < app.MaxRequestChats+1; i++ {
		o := newOutsider(t, w)
		all = append(all, o)
		o.write(t, bob, 1, base+int64(i+1)*1000)
	}
	got := requests(t, bob)
	if len(got) != app.MaxRequestChats {
		t.Fatalf("%d requests, want %d", len(got), app.MaxRequestChats)
	}
	if _, ok := got[all[0].hex()]; ok {
		t.Fatal("the oldest request stayed")
	}
	if _, ok := got[all[len(all)-1].hex()]; !ok {
		t.Fatal("the newest request is missing")
	}
	gateHas(t, bob, dmOf(alice.node), "своё")
}

func TestARequestHoldsFiftyMessagesUntilItIsAccepted(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	var logged bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })

	o := newOutsider(t, w)
	for s := uint64(1); s <= app.MaxRequestMessages+5; s++ {
		o.write(t, bob, s, int64(1000+s))
	}
	count := func() int {
		p, err := bob.app.ChatHistory(context.Background(), dmOf(o.node), "", 200)
		if err != nil {
			t.Fatal(err)
		}
		return len(p.Messages)
	}
	if n := count(); n != app.MaxRequestMessages {
		t.Fatalf("%d messages in a request, want %d", n, app.MaxRequestMessages)
	}
	// a page of a sync is held to the same room
	p := newOutsider(t, w)
	p.page(t, bob, 1, app.MaxRequestMessages+10, 5000)
	if n := bob.eng.Log().AuthorSeq(p.conv(bob), p.conv(bob).Peer); n != app.MaxRequestMessages {
		t.Fatalf("a sync page left %d events, want %d", n, app.MaxRequestMessages)
	}
	lines := strings.Count(logged.String(), "request-full")
	if lines != 1 {
		t.Fatalf("%d log lines for one reason within a minute:\n%s", lines, logged.String())
	}
	if strings.Contains(logged.String(), "письмо") || strings.Contains(logged.String(), o.hex()) {
		t.Fatalf("the log names the sender or the text:\n%s", logged.String())
	}
	if err := bob.app.AcceptRequest(o.hex(), ""); err != nil {
		t.Fatal(err)
	}
	o.write(t, bob, app.MaxRequestMessages+1, 9000)
	if n := count(); n != app.MaxRequestMessages+1 {
		t.Fatalf("after accepting: %d messages", n)
	}
}

func TestDismissingAllRequestsKeepsAnsweredChats(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob, alice := ns[1], ns[0]
	bob.befriend(t, alice)
	alice.befriend(t, bob)
	gatePost(t, w, bob, dmOf(alice.node), "своё", "")
	if err := bob.app.DeleteContact(alice.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for i := 0; i < 3; i++ {
		newOutsider(t, w).write(t, bob, 1, int64(1000+i))
	}
	n, err := bob.app.DismissRequests()
	if err != nil || n != 3 {
		t.Fatalf("DismissRequests: %d %v", n, err)
	}
	if got := requests(t, bob); len(got) != 0 {
		t.Fatalf("left: %+v", got)
	}
	gateHas(t, bob, dmOf(alice.node), "своё")
}

// Requests are ordered by when they appeared here: the date a sender writes into an event decides nothing.
func TestRequestsDatedAheadDoNotShutOutAnHonestStranger(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	ahead := w.clk.Now().AddDate(10, 0, 0).UnixMilli()
	var first *outsider
	for i := 0; i < app.MaxRequestChats; i++ {
		o := newOutsider(t, w)
		if first == nil {
			first = o
		}
		o.write(t, bob, 1, ahead+int64(i))
	}
	honest := newOutsider(t, w)
	honest.write(t, bob, 1, w.clk.Now().UnixMilli())
	got := requests(t, bob)
	if len(got) != app.MaxRequestChats {
		t.Fatalf("%d requests, want %d", len(got), app.MaxRequestChats)
	}
	if _, ok := got[honest.hex()]; !ok {
		t.Fatal("the honest request is gone")
	}
	if _, ok := got[first.hex()]; ok {
		t.Fatal("the request that appeared first stayed")
	}
}

// With contacts only, a stranger whose request was there before gets no answer to what they announce or ask for.
func TestContactsOnlyAnswersNoIHaveAndNoWantOfAStranger(t *testing.T) {
	w, ns, _ := team(t, 2)
	bob := ns[1]
	ctx := context.Background()
	o := newOutsider(t, w)
	o.write(t, bob, 1, w.clk.Now().UnixMilli())
	w.drain()
	contactsOnly(bob)
	cid := o.conv(bob).ID
	before := sentTo(w, bob.node, o.node)
	for _, m := range []*convlog.Sync{
		{M: &convlog.Sync_Ihave{Ihave: &convlog.IHave{Conv: cid[:], Have: []*convlog.Have{{Author: o.pub[:], Seq: 9}}}}},
		{M: &convlog.Sync_Want{Want: &convlog.Want{Conv: cid[:], Have: []*convlog.Have{{Author: o.pub[:], Seq: 0}}}}},
	} {
		b, err := convlog.EncodeSync(m)
		if err != nil {
			t.Fatal(err)
		}
		bob.app.OnIncoming(ctx, o.node, &chatpb.PersonalMessageProto{ConvSync: b})
		w.drain()
		if n := sentTo(w, bob.node, o.node) - before; n != 0 {
			t.Fatalf("%T: %d letters went to the stranger", m.M, n)
		}
	}
}
