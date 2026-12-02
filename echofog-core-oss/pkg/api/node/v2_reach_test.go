package node

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/links"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

// Reachability of a desktop without a listener of its own through the entry node it is connected to
// (the relay). The clients here are built the way the desktop builds them: no listener, no advertised
// address. The only injected network edge of a client is its in-memory session to the entry node (in
// the field: the bootstrap entry). Between two clients there is no other way than the relay.

// ---- the stand ------------------------------------------------------------------------------------------------

// newV2Entry is the entry node: a stack with listeners and the relay role. It does not relay mail, so
// nothing here can pass through a mailbox.
func newV2Entry(t *testing.T) *v2Peer {
	t.Helper()
	r := newV2Peer(t, "entry")
	r.api.v2h.Roles = []v2node.Role{v2node.RoleRelay}
	r.other = r
	r.start()
	return r
}

// asClient makes the stack, from its next start, a desktop without a listener: nothing to accept on,
// nothing to advertise, every dial is the runtime's own, and chat/2 looks accounts up the way the
// product does (what the node already knows, then a bundle over a session), not in the test directory.
func asClient(p *v2Peer) {
	p.api.v2h.ChatDir = nil
	p.api.v2h.Listen = func(*identity.Device) ([]carrier.Listener, []cards.Listener) { return nil, nil }
	p.api.v2h.AccessListener = nil
	p.api.v2h.Dialer = func(rt *v2node.Runtime) links.Dialer {
		keepTheClockCheckOffTheNetwork(rt.Clock())
		return rt
	}
}

func newV2Client(t *testing.T, name string) *v2Peer {
	t.Helper()
	p := newV2Peer(t, name)
	asClient(p)
	return p
}

func v2RuntimeOf(p *v2Peer) *v2node.Runtime {
	p.api.v2l.Lock()
	defer p.api.v2l.Unlock()
	return p.api.v2s.rt
}

func v2DeviceOf(p *v2Peer) v2node.DeviceID { return v2RuntimeOf(p).Self().DeviceID }

// joinEntry gives the client a live session to a listening stack (the entry node, or a public owner),
// which the client holds as the initiator. It returns once the other side holds the session too: only
// then can a relay route to the client. A dial of the node's own (the keeper redials stored cards)
// that is in flight to the same device hands its failure to this one, so the join is tried again.
func joinEntry(t *testing.T, p, entry *v2Peer) {
	t.Helper()
	diagEntry = entry
	st, err := entry.api.GetAccessStatus()
	require.NoError(t, err)
	l, err := objects.ParseLink(st.Link)
	require.NoError(t, err)
	card, err := l.Verify(time.Now())
	require.NoError(t, err)
	var last error
	require.Eventually(t, func() bool {
		pair := memcarrier.NewQUIC()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		select {
		case entry.queue().ch <- pair.Server:
		case <-ctx.Done():
			last = ctx.Err()
			return false
		}
		_, _, last = v2RuntimeOf(p).Session(ctx, v2DeviceOf(entry), v2node.DialOpt{Card: card, Carrier: pair.Client})
		return last == nil
	}, 30*time.Second, 200*time.Millisecond, "the client reaches the listening stack")
	require.NoError(t, last)
	device := v2DeviceOf(p)
	eventually(t, "the listening stack holds the client's session", func() bool {
		for _, s := range v2RuntimeOf(entry).Status().Sessions {
			if s.Device == device {
				return true
			}
		}
		return false
	})
}

// v2HasMessage says whether the history of a chat holds a message with this text.
func v2HasMessage(p *v2Peer, ref ChatRef, text string) bool {
	page, err := p.api.ChatHistory(ref, "", 50)
	if err != nil {
		return false
	}
	for _, m := range page.Messages {
		if m.Text == text {
			return true
		}
	}
	return false
}

func v2SendAndSee(t *testing.T, from, to *v2Peer, text string) {
	t.Helper()
	_, err := from.api.ChatSend(ChatRef{Kind: "dm", ID: to.wantNode()}, SendRequest{Text: text})
	require.NoError(t, err)
	ok := false
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if v2HasMessage(to, ChatRef{Kind: "dm", ID: from.wantNode()}, text) {
			ok = true
			break
		}
	}
	if !ok {
		diagSide(t, "FROM", from)
		diagSide(t, "TO", to)
		diagSide(t, "ENTRY", diagEntry)
	}
	require.True(t, ok, "the message arrives: "+text)
}

var diagEntry *v2Peer

func diagSide(t *testing.T, name string, p *v2Peer) {
	if p == nil {
		return
	}
	rt := v2RuntimeOf(p)
	st := rt.Status()
	self := rt.Self().DeviceID
	t.Logf("DIAG %s device %x: %d sessions", name, self[:4], len(st.Sessions))
	for _, s := range st.Sessions {
		peer := s.Device
		t.Logf("DIAG   %s peer %x path %v paths %v away %v", name, peer[:4], s.Path, s.Paths, s.GoingAway)
	}
	cs := rt.Chat().Stats()
	t.Logf("DIAG   %s outbox %d", name, cs.Outbox)
}

// v2KeepAsContact makes the other side a contact of p, whether the product already did or the first
// message still waits as a request.
func v2KeepAsContact(t *testing.T, p, other *v2Peer) {
	t.Helper()
	eventually(t, "the other side is a contact or has a request", func() bool {
		cs, err := p.api.GetContacts()
		if err != nil {
			return false
		}
		for _, c := range cs {
			if c.PeerID == other.wantNode() {
				return true
			}
		}
		return p.api.AcceptMessageRequest(other.wantNode(), "") == nil
	})
}

// v2ReachContacts: a hands out its contact link, b opens it, both write to each other.
func v2ReachContacts(t *testing.T, a, b *v2Peer) {
	t.Helper()
	var link string
	var linkErr string
	require.Eventually(t, func() bool {
		st, err := a.api.GetAccessStatus()
		if err != nil {
			return false
		}
		link, linkErr = st.Link, st.LinkError
		return link != ""
	}, 10*time.Second, 100*time.Millisecond, "a client behind the entry node hands out a contact link")
	require.Empty(t, linkErr)

	l, err := objects.ParseLink(link)
	require.NoError(t, err)
	require.NotEmpty(t, l.Secret, "the link of a client carries an access secret (it is not a public card)")
	card, err := l.Verify(time.Now())
	require.NoError(t, err)
	require.Equal(t, objects.ScopeInvite, card.Scope)
	require.Equal(t, []carrier.Attempt{{Kind: carrier.AttemptRelay}}, carrier.Plan(card, carrier.LocalInfo{}),
		"the card names no direct address: the way to the client goes through its entry node")

	// the way to a new invitation exists once the entry node has the registration, so opening is retried
	var aNode string
	var joinErr error
	require.Eventually(t, func() bool {
		aNode, joinErr = b.api.JoinInvite(link)
		return joinErr == nil
	}, 30*time.Second, time.Second, "b opens the link of a client that has no listener")
	require.NoError(t, joinErr)
	require.Equal(t, a.wantNode(), aNode)

	v2SendAndSee(t, b, a, "B пишет A через узел входа")
	v2KeepAsContact(t, a, b)
	v2SendAndSee(t, a, b, "A отвечает B")
}

// ---- contact link -----------------------------------------------------------------------------------------------

// A client without a listener hands out a contact link; the other client opens it; messages go both
// ways through the shared entry node.
func TestV2ReachContactLinkThroughTheEntry(t *testing.T) {
	entry := newV2Entry(t)
	a, b := newV2Client(t, "reach-a"), newV2Client(t, "reach-b")
	a.start()
	b.start()
	joinEntry(t, a, entry)
	joinEntry(t, b, entry)

	v2ReachContacts(t, a, b)
}

// The first session is not the last one: after both clients restart, the one that handed out the link
// writes first, so each side has to find the other again with what it kept from the first session
// (handshake.md §5: the invitation is used up, the contact comes back with its own pass).
func TestV2ReachContactComesBackAfterARestart(t *testing.T) {
	entry := newV2Entry(t)
	a, b := newV2Client(t, "again-a"), newV2Client(t, "again-b")
	a.start()
	b.start()
	joinEntry(t, a, entry)
	joinEntry(t, b, entry)
	v2ReachContacts(t, a, b)

	a.api.stopV2()
	b.api.stopV2()
	require.NoError(t, a.api.startV2())
	require.NoError(t, b.api.startV2())
	joinEntry(t, a, entry)
	joinEntry(t, b, entry)

	v2SendAndSee(t, a, b, "A пишет первым после перезапуска")
	v2SendAndSee(t, b, a, "и B отвечает")
}

// ---- what must stay closed ------------------------------------------------------------------------------------

// v2PublicCard is the public card of a stack that listens.
func v2PublicCard(t *testing.T, p *v2Peer) *objects.Card {
	t.Helper()
	st, err := p.api.GetAccessStatus()
	require.NoError(t, err)
	l, err := objects.ParseLink(st.Link)
	require.NoError(t, err)
	card, err := l.Verify(time.Now())
	require.NoError(t, err)
	return card
}

// requireClosedByNodeID: a stranger that knows the node ID of a client and holds a card of it (the
// public card it had while it listened) gets no circuit and no session through the entry node.
func requireClosedByNodeID(t *testing.T, entry, client *v2Peer, old *objects.Card) {
	t.Helper()
	stranger := newV2Client(t, "closed-stranger")
	stranger.start()
	joinEntry(t, stranger, entry)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _, err := v2RuntimeOf(stranger).Session(ctx, v2DeviceOf(client), v2node.DialOpt{Card: old, ViaRelay: true})
	require.Error(t, err, "the node ID and a card are not enough to reach a node without a listener")
}

// A node without a listener is reached by a rendezvous ID only. Otherwise the node ID, which any
// former contact or member knows, reaches it, and the entry node tells anybody whether it is online.
func TestV2ReachClientIsNotServedByItsNodeID(t *testing.T) {
	entry := newV2Entry(t)
	c := newV2Peer(t, "closed-c")
	c.other = c
	c.start()
	old := v2PublicCard(t, c)
	c.api.stopV2()
	asClient(c)
	require.NoError(t, c.api.startV2())
	joinEntry(t, c, entry)

	requireClosedByNodeID(t, entry, c, old)
}

// ---- members of one space -------------------------------------------------------------------------------------

// v2Space is what v2SpaceOfStrangers leaves: the two members, their space, the entry node and the
// public card b had while it listened.
type v2Space struct {
	entry, b, c *v2Peer
	id          string
	bPublic     *objects.Card
}

// v2SpaceOfStrangers: an owner and two members who, at the end, are contacts of the owner only, both
// clients without a listener. The space is set up while all three have listeners and the two members
// are contacts too (joining as a stranger and learning a stranger's account are other tasks, so the
// stand does not depend on them). Then the two drop each other from their contacts and all restart
// without the test directory. The members become clients one after the other, as nothing but the
// author itself carries a group event in a small space:
//
//  1. b comes back without a listener while the owner and c still listen; b holds a session to each of
//     them. A message of b reaches c. Events of one author are numbered, so whatever b put into the
//     group log when it started is either with c or visibly missing there and asked for.
//  2. The owner goes offline.
//  3. c comes back without a listener, connected to the entry node only. The only way from c to b
//     goes through the entry node, by what c got from b in step 1.
//
// What a member stored while it or the other had a listener stays stored (an old card whose addresses
// nobody answers on).
func v2SpaceOfStrangers(t *testing.T) v2Space {
	t.Helper()
	entry := newV2Entry(t)
	net := newV2Net()
	owner := newV2Peer(t, "space-owner")
	b, c := newV2Peer(t, "space-b"), newV2Peer(t, "space-c")
	all := []*v2Peer{owner, b, c}
	for _, p := range all {
		p.net, p.all = net, all
		p.other = owner
		p.start()
		net.register(v2DeviceOf(p), p.queue())
	}
	owner.other = b
	befriend(t, owner, b)
	befriend(t, owner, c)
	befriend(t, b, c) // for the setup only, dropped below

	g, err := owner.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	// one after the other, as TestV2VoiceRoomOfThree does it
	for i, p := range []*v2Peer{b, c} {
		inv, err := owner.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
		require.NoError(t, err)
		_, err = p.api.JoinGroup(inv.Link)
		require.NoError(t, err)
		want := all[:i+2]
		eventually(t, fmt.Sprintf("%d members see each other", len(want)), func() bool {
			for _, q := range want {
				ms, err := q.api.ListGroupMembers(g.ID)
				if err != nil || len(ms) != len(want) {
					return false
				}
			}
			return true
		})
	}

	bPublic := v2PublicCard(t, b)
	require.NoError(t, b.api.DeleteContact(c.wantNode()))
	require.NoError(t, c.api.DeleteContact(b.wantNode()))
	for _, p := range []*v2Peer{owner, c} { // still with listeners
		p.api.stopV2()
		p.api.v2h.ChatDir = nil
		require.NoError(t, p.api.startV2())
	}

	b.api.stopV2()
	asClient(b)
	require.NoError(t, b.api.startV2())
	joinEntry(t, b, entry)
	joinEntry(t, b, owner)
	joinEntry(t, b, c)
	_, err = b.api.SendGroupMessage(g.ID, "b теперь без слушателя")
	require.NoError(t, err)
	eventually(t, "while c still listens, it gets the message of b", func() bool {
		return v2HasMessage(c, ChatRef{Kind: "group", ID: g.ID}, "b теперь без слушателя")
	})

	owner.api.stopV2()
	c.api.stopV2()
	asClient(c)
	require.NoError(t, c.api.startV2())
	joinEntry(t, c, entry)
	// the stand is sound only if the two are not contacts of each other
	cs, err := b.api.GetContacts()
	require.NoError(t, err)
	for _, x := range cs {
		require.NotEqual(t, c.wantNode(), x.PeerID, "b and c are not contacts")
	}
	return v2Space{entry: entry, b: b, c: c, id: g.ID, bPublic: bPublic}
}

// A member writes directly to another member it never had a link of: the shared space tells where
// that member is.
func TestV2ReachSpaceMemberDirectMessage(t *testing.T) {
	sp := v2SpaceOfStrangers(t)
	b, c := sp.b, sp.c

	key := c.api.GetMyPubKey()
	var addErr error
	require.Eventually(t, func() bool {
		addErr = b.api.NewContact(dto.ContactDTO{PubKey: key})
		return addErr == nil
	}, 30*time.Second, time.Second, "a member of a shared space can be added by its key")
	require.NoError(t, addErr)
	v2SendAndSee(t, b, c, "напрямую участнику пространства")
}

// With the owner offline a message of one member still reaches the other, and not by the way of the
// node ID: members connect to each other by what the space told them. The second half is needed here:
// in this stand c still holds the public card and the prekeys b had while it listened, so a node ID
// the entry node serves would carry the message too. A member that never listened has no such card.
func TestV2ReachSpaceMessageWithoutTheOwner(t *testing.T) {
	sp := v2SpaceOfStrangers(t)

	_, err := sp.c.api.SendGroupMessage(sp.id, "владелец не в сети")
	require.NoError(t, err)
	eventually(t, "b gets the message of c while the owner is away", func() bool {
		return v2HasMessage(sp.b, ChatRef{Kind: "group", ID: sp.id}, "владелец не в сети")
	})
	requireClosedByNodeID(t, sp.entry, sp.b, sp.bPublic)
}
