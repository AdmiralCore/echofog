package app_test

import (
	"bytes"
	"context"
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
)

var (
	forgotten []([32]byte) // the introductions the app told the chat to forget
	closedQ   []string     // the link queues the app closed
)

func (p *chatPort) ForgetIntro(node [32]byte) { forgotten = append(forgotten, node) }

// queueRuntime is a runtime with link queues.
type queueRuntime struct{ *fakeRuntime }

func (queueRuntime) CloseLinkQueue(name string) error {
	closedQ = append(closedQ, name)
	return nil
}

// profiles are the profile letters of from that are on the wire.
func (n *chatNet) profiles(from [32]byte) (out []*chatpb.Profile) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, l := range n.queue {
		if p := l.pm.GetProfile(); p != nil && l.from == from {
			out = append(out, p)
		}
	}
	return out
}

func TestALetterByAPersonalLinkMakesAMutualContact(t *testing.T) {
	_, a, b := strangerWrites(t)
	b.app.LinkLetter(a.node, false)
	if cs, err := b.app.Contacts(); err != nil || len(cs) != 1 || cs[0].Node != a.nodeHex() {
		t.Fatalf("contacts: %+v, %v", cs, err)
	}
	if reqs, _ := b.app.Requests(); len(reqs) != 0 {
		t.Fatalf("still a request: %+v", reqs)
	}
}

func TestALetterByThePublicLinkWaitsAmongTheNewOnes(t *testing.T) {
	_, a, b := strangerWrites(t)
	if l, err := b.app.LinkRequests(); err != nil || len(l) != 0 {
		t.Fatalf("a request that came by no link: %+v, %v", l, err)
	}
	var told []app.NoticeKind
	defer b.app.Subscribe(func(n app.Notice) { told = append(told, n.Kind) })()
	b.app.LinkLetter(a.node, true)
	l, err := b.app.LinkRequests()
	if err != nil || len(l) != 1 || l[0].Ref != dm(a.nodeHex()) || !l[0].ByLink {
		t.Fatalf("new by link: %+v, %v", l, err)
	}
	// no contact: calls and presence treat it as a stranger
	if cs, _ := b.app.Contacts(); len(cs) != 0 {
		t.Fatalf("contacts: %+v", cs)
	}
	if !slices.Contains(told, app.NoticeLinkRequest) {
		t.Fatalf("notices: %v", told)
	}
}

func TestAnAnswerOrAddingMakesTheOneByThePublicLinkMutual(t *testing.T) {
	for name, do := range map[string]func(a, b *chatNode) error{
		"answer": func(a, b *chatNode) error {
			_, err := b.app.ChatSend(context.Background(), dm(a.nodeHex()), app.SendReq{Text: "ответ"})
			return err
		},
		"add": func(a, b *chatNode) error { return b.app.AcceptRequest(a.nodeHex(), "") },
	} {
		t.Run(name, func(t *testing.T) {
			_, a, b := strangerWrites(t)
			b.app.LinkLetter(a.node, true)
			if err := do(a, b); err != nil {
				t.Fatal(err)
			}
			if cs, _ := b.app.Contacts(); len(cs) != 1 {
				t.Fatalf("contacts: %+v", cs)
			}
			if l, _ := b.app.LinkRequests(); len(l) != 0 {
				t.Fatalf("still new: %+v", l)
			}
		})
	}
}

func TestDismissingForgetsTheQueueOfTheOtherSide(t *testing.T) {
	_, a, b := strangerWrites(t)
	b.app.LinkLetter(a.node, true)
	forgotten = nil
	if err := b.app.DismissRequest(a.nodeHex()); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(forgotten, a.node) {
		t.Fatal("the introduction is kept")
	}
	if l, _ := b.app.LinkRequests(); len(l) != 0 {
		t.Fatalf("new by link: %+v", l)
	}
}

func TestRevokingThePublicLinkClosesItsQueueAndKeepsTheNewOnes(t *testing.T) {
	_, a, b := strangerWrites(t)
	b.app.LinkLetter(a.node, true)
	closedQ = nil
	cfg := b.cfg
	cfg.Runtime = queueRuntime{b.rig.rt}
	again, err := app.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.RevokePublicLink(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(closedQ, []string{"contact"}) {
		t.Fatalf("closed: %v", closedQ)
	}
	if l, _ := b.app.LinkRequests(); len(l) != 1 {
		t.Fatalf("new by link: %+v", l)
	}
}

// mutual gives two contacts that have written to each other.
func mutual(t *testing.T) (*chatNet, *chatNode, *chatNode) {
	t.Helper()
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	b.befriend(t, a)
	for _, p := range [][2]*chatNode{{a, b}, {b, a}} {
		if _, err := p[0].app.ChatSend(context.Background(), dm(p[1].nodeHex()), app.SendReq{Text: "привет"}); err != nil {
			t.Fatal(err)
		}
		net.run(t)
	}
	return net, a, b
}

func TestAMutualContactGetsTheProfileAndFiveEditsMakeOneLetter(t *testing.T) {
	net, a, b := newChatPair(t)
	ctx := context.Background()
	if err := a.app.SetOwnProfile(ctx, "Первое", nil); err != nil {
		t.Fatal(err)
	}
	a.befriend(t, b)
	b.befriend(t, a)
	if _, err := b.app.ChatSend(ctx, dm(a.nodeHex()), app.SendReq{Text: "привет"}); err != nil {
		t.Fatal(err)
	}
	net.run(t) // the first letter of b: a answers with its profile
	if name, _, ok := b.app.ContactProfile(a.nodeHex()); !ok || name != "Первое" {
		t.Fatalf("the profile at b: %q %v", name, ok)
	}
	for _, n := range []string{"Два", "Три", "Четыре", "Пять", "Шесть"} {
		if err := a.app.SetOwnProfile(ctx, n, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := net.profiles(a.node); len(got) != 0 {
		t.Fatalf("%d profile letters before the pause is over", len(got))
	}
	a.timers.fire()
	if got := net.profiles(a.node); len(got) != 1 || got[0].GetName() != "Шесть" {
		t.Fatalf("after the pause: %v", got)
	}
	net.run(t)
	if name, _, _ := b.app.ContactProfile(a.nodeHex()); name != "Шесть" {
		t.Fatalf("the profile at b: %q", name)
	}
	list, err := b.app.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
}

func TestOneByThePublicLinkGetsNoProfileBeforeItIsAdded(t *testing.T) {
	net, a, b := strangerWrites(t)
	if err := b.app.SetOwnProfile(context.Background(), "Имя", nil); err != nil {
		t.Fatal(err)
	}
	b.app.LinkLetter(a.node, true)
	b.timers.fire()
	if got := net.profiles(b.node); len(got) != 0 {
		t.Fatalf("a profile for one not added: %v", got)
	}
	if err := b.app.AcceptRequest(a.nodeHex(), ""); err != nil {
		t.Fatal(err)
	}
	if got := net.profiles(b.node); len(got) != 1 {
		t.Fatalf("after adding: %v", got)
	}
}

func TestAnOlderOrOversizedProfileIsDropped(t *testing.T) {
	_, a, b := mutual(t)
	take := func(version uint64, name string, avatar []byte) {
		b.app.OnIncoming(context.Background(), a.node, &chatpb.PersonalMessageProto{
			Profile: &chatpb.Profile{Version: version, Name: name, Avatar: avatar}})
	}
	take(5, "Новое", nil)
	take(3, "Старое", nil)
	take(9, "Крупное", append([]byte{0xff, 0xd8, 0xff}, bytes.Repeat([]byte{1}, chatpb.MaxAvatar)...))
	if name, _, ok := b.app.ContactProfile(a.nodeHex()); !ok || name != "Новое" {
		t.Fatalf("the profile: %q %v", name, ok)
	}
}

// "Only contacts may write" does not shut out the one who came by a link of ours.
func TestOnlyContactsLetsInTheFirstLetterByALink(t *testing.T) {
	for name, public := range map[string]bool{"personal": false, "public": true, "none": false} {
		t.Run(name, func(t *testing.T) {
			net, a, b := newChatPair(t)
			b.app.SetMessagePolicy(func() string { return app.WritersContacts })
			a.befriend(t, b)
			if _, err := a.app.ChatSend(context.Background(), dm(b.nodeHex()), app.SendReq{Text: "hello"}); err != nil {
				t.Fatal(err)
			}
			if name != "none" {
				b.app.LinkLetter(a.node, public)
			}
			net.run(t)
			list, err := b.app.Conversations()
			if err != nil {
				t.Fatal(err)
			}
			if got := len(list) == 1 && list[0].Last != nil; got != (name != "none") {
				t.Fatalf("the letter arrived: %v (%+v)", got, list)
			}
			if cs, _ := b.app.Contacts(); len(cs) != 0 != (name == "personal") {
				t.Fatalf("contacts: %+v", cs)
			}
			if l, _ := b.app.LinkRequests(); len(l) != 0 != public {
				t.Fatalf("new by link: %+v", l)
			}
		})
	}
}

func TestAContactThatHidesItsPresenceIsNotShownOnline(t *testing.T) {
	net, a, b := mutual(t)
	b.rig.rt.status = node.Status{Sessions: []node.SessionStatus{{Node: node.NodeID(a.node), Device: node.DeviceID(a.node)}}}
	row := func() app.ConvEntry {
		t.Helper()
		list, err := b.app.Conversations()
		if err != nil || len(list) != 1 {
			t.Fatalf("%+v, %v", list, err)
		}
		return list[0]
	}
	if e := row(); !e.Online || e.HidesPresence {
		t.Fatalf("before: %+v", e)
	}
	set := func(on bool) {
		t.Helper()
		if err := a.app.SetHidePresence(on); err != nil {
			t.Fatal(err)
		}
		if a.app.HidePresence() != on {
			t.Fatalf("the setting reads %v", !on)
		}
		a.timers.fire()
		net.run(t)
	}
	set(true) // neither side has a name: the flag goes all the same
	if e := row(); e.Online || !e.HidesPresence || e.Name == "" {
		t.Fatalf("hidden: %+v", e)
	}
	// nothing is told as read before the chat is opened
	if _, err := b.app.ChatSend(context.Background(), dm(a.nodeHex()), app.SendReq{Text: "ещё"}); err != nil {
		t.Fatal(err)
	}
	if reads := net.run(t); len(reads) != 0 {
		t.Fatalf("told as read unopened: %d", len(reads))
	}
	set(false)
	if e := row(); !e.Online || e.HidesPresence {
		t.Fatalf("shown again: %+v", e)
	}
}
