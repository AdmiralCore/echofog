package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A request that came over a direct session carries no mark of a link: the answer accepts it all the same.
func TestAnAnswerToARequestMakesItMutualAndArrives(t *testing.T) {
	net, a, b := strangerWrites(t)
	if _, err := b.app.ChatSend(context.Background(), dm(a.nodeHex()), app.SendReq{Text: "ответ"}); err != nil {
		t.Fatal(err)
	}
	net.drain(t)
	if cs, _ := b.app.Contacts(); len(cs) != 1 || cs[0].Node != a.nodeHex() {
		t.Fatalf("contacts: %+v", cs)
	}
	list, err := a.app.Conversations()
	if err != nil || len(list) != 1 || list[0].Last == nil || list[0].Last.Text != "ответ" {
		t.Fatalf("at the other side: %+v, %v", list, err)
	}
}

func TestAnAnswerToADismissedRequestStillFails(t *testing.T) {
	_, a, b := strangerWrites(t)
	if err := b.app.DismissRequest(a.nodeHex()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.app.ChatSend(context.Background(), dm(a.nodeHex()), app.SendReq{Text: "ответ"}); err == nil {
		t.Fatal("the answer was taken")
	}
	if cs, _ := b.app.Contacts(); len(cs) != 0 {
		t.Fatalf("contacts: %+v", cs)
	}
}

func TestAContactAddedByHandGetsTheProfileAtOnce(t *testing.T) {
	net, a, b := newChatPair(t)
	if err := a.app.SetOwnProfile(context.Background(), "Имя", nil); err != nil {
		t.Fatal(err)
	}
	a.timers.fire()
	a.befriend(t, b)
	if got := net.profiles(a.node); len(got) != 1 {
		t.Fatalf("at once: %v", got)
	}
}

// The first one adds before the other side has: its profile is dropped there and goes again once the
// other side shows that it has added.
func TestTheProfileDroppedBeforeTheOtherSideAddedGoesAgain(t *testing.T) {
	net, a, b := newChatPair(t)
	ctx := context.Background()
	for n, name := range map[*chatNode]string{a: "Первый", b: "Второй"} {
		if err := n.app.SetOwnProfile(ctx, name, nil); err != nil {
			t.Fatal(err)
		}
		n.timers.fire()
	}
	a.befriend(t, b)
	net.run(t)
	b.befriend(t, a)
	net.run(t)
	for _, p := range [][2]*chatNode{{a, b}, {b, a}} {
		if _, _, ok := p[0].app.ContactProfile(p[1].nodeHex()); !ok {
			t.Fatalf("no profile of %s", p[1].nodeHex()[:8])
		}
	}
}

func TestAChangeOfTheProfileGoesOnceToEveryContact(t *testing.T) {
	net, a, b := mutual(t) // no names so far: no profile has gone
	ctx := context.Background()
	for _, n := range []string{"Раз", "Два"} {
		if err := a.app.SetOwnProfile(ctx, n, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := net.profiles(a.node); len(got) != 0 {
		t.Fatalf("before the pause is over: %v", got)
	}
	a.timers.fire()
	if got := net.profiles(a.node); len(got) != 1 || got[0].GetName() != "Два" {
		t.Fatalf("after the pause: %v", got)
	}
	net.run(t)
	if name, _, _ := b.app.ContactProfile(a.nodeHex()); name != "Два" {
		t.Fatalf("at b: %q", name)
	}
}

// The window hands the same profile at every start: nothing is due then, and one that has not shown it
// has us gets no letter more.
func TestTheSameProfileSetAgainSendsNothing(t *testing.T) {
	net, a, b := newChatPair(t)
	ctx := context.Background()
	if err := a.app.SetOwnProfile(ctx, "Имя", nil); err != nil {
		t.Fatal(err)
	}
	a.timers.fire()
	a.befriend(t, b) // b has not added a
	for range 3 {
		if err := a.app.SetOwnProfile(ctx, "Имя", nil); err != nil {
			t.Fatal(err)
		}
		a.timers.fire()
	}
	if got := net.profiles(a.node); len(got) != 1 {
		t.Fatalf("%d profile letters", len(got))
	}
}
