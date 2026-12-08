package v2api

import (
	"context"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// knows is a directory that knows one account.
type knows struct{ dl *objects.DeviceList }

func (k knows) Resolve(context.Context, [32]byte) (*dht.Resolved, error) {
	return &dht.Resolved{Devices: k.dl}, nil
}

// What another device of the account writes goes in through the events Compose builds, which is the way of the desktop
// and the phone (MULTIDEVICE-3-SYNC).
func TestComposeTakesWhatAnotherDeviceOfTheAccountSays(t *testing.T) {
	h, friend := newHost(t, nil), newHost(t, nil)
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	// a contact whose account key the node can look up
	list, err := friend.account.SealSingleDeviceList(friend.device, uint64(time.Now().Unix()), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(list, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	h.cfg.ChatDir = knows{dl}
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	sibling, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer sibling.Destroy()
	if _, err := c.Runtime.AddLinkedDevice(sibling.Public()); err != nil {
		t.Fatal(err)
	}
	self := [32]byte(h.account.NodeID())
	say := func(device [32]byte, pm *chatpb.PersonalMessageProto) {
		t.Helper()
		if err := seen.ChatEvents.Message(chat.Incoming{From: self, Device: device, Message: pm, Stored: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}

	contact, _ := AccountPub(friend.account.Public())
	contactNode := convsync.NodeOf(contact)
	hexNode := hex.EncodeToString(contactNode[:])
	dm := c.Convs.DM(contact)

	// the contact writes, and the person takes the request: a contact, with a message not read yet
	theirs, err := convsync.New(convsync.Config{
		Pub: contact, Sign: friend.account.Sign, Store: friend.store.Store("v2/test-friend"), IDs: c.IDs,
		Net: c.States.Wrap(LazyChat{&RuntimeRef{}}), Dir: Directory{Ref: &RuntimeRef{}, Own: contact}, Now: time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := AccountPub(h.account.Public())
	hello, helloID, err := theirs.Log().AppendMessage(theirs.DM(mine), "привет", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	if err := seen.ChatEvents.Message(chat.Incoming{From: contactNode, Message: &chatpb.PersonalMessageProto{ConvEvent: hello}, Stored: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := c.App.AcceptRequest(hexNode, "друг"); err != nil {
		t.Fatal(err)
	}
	unread := func() int {
		t.Helper()
		l, err := c.App.Conversations()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range l {
			if e.Ref.ID == hexNode {
				return e.Unread
			}
		}
		t.Fatalf("no chat with the contact: %+v", l)
		return 0
	}
	if unread() != 1 {
		t.Fatalf("unread %d before the word", unread())
	}

	// a copy of what the other device wrote: its log is its own, the account key signs
	pub, _ := AccountPub(h.account.Public())
	other, err := convsync.New(convsync.Config{
		Pub: pub, Sign: h.account.Sign, Store: h.store.Store("v2/test-other-device"), IDs: c.IDs,
		Net: c.States.Wrap(LazyChat{&RuntimeRef{}}), Dir: Directory{Ref: &RuntimeRef{}, Own: pub}, Now: time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, id, err := other.Log().AppendMessage(other.DM(contact), "с другого устройства", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	cp := &chatpb.PersonalMessageProto{ConvEvent: raw, Metadata: convsync.OwnCopyPrefix + hexNode}

	say([32]byte{9}, cp)
	if _, ok := c.Convs.Log().Message(dm, id); ok {
		t.Fatal("a device that is not in the list was heard")
	}
	say(sibling.Public().ID(), cp)
	if m, ok := c.Convs.Log().Message(dm, id); !ok || m.Text != "с другого устройства" {
		t.Fatalf("the copy is not in the chat: %+v %v", m, ok)
	}

	word := func(body string) *chatpb.PersonalMessageProto {
		return &chatpb.PersonalMessageProto{Metadata: "fogsync1:" + body}
	}
	ref := app.ChatRef{Kind: app.KindDM, ID: hexNode}
	until := time.Now().Add(time.Hour).Unix()
	say(sibling.Public().ID(), word(fmt.Sprintf(`{"k":"mute","t":%q,"i":%q,"u":%d}`, app.KindDM, hexNode, until)))
	if got, err := c.App.ChatMutedUntil(ref); err != nil || got != until {
		t.Fatalf("muted until %d, %v", got, err)
	}

	say(sibling.Public().ID(), word(fmt.Sprintf(`{"k":"read","t":%q,"i":%q,"e":%q}`, app.KindDM, hexNode, hex.EncodeToString(helloID[:]))))
	if unread() != 0 {
		t.Fatalf("unread %d after the other device read", unread())
	}

	var states []app.CallState
	c.App.Ring().Subscribe(func(e app.CallEvent) { states = append(states, e.State) })
	c.App.Ring().Handle(contactNode, &chatpb.CallSignal{CallId: "call_here", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}, time.Now())
	say(sibling.Public().ID(), word(`{"k":"call","call":"call_here"}`))
	if len(states) == 0 || states[len(states)-1] != app.CallElsewhere {
		t.Fatalf("call states %v", states)
	}
}

// The chat port the app layer of a composed node has can write to one other device: the history is handed over by it.
func TestTheChatPortOfAComposedNodeWritesToOneOwnDevice(t *testing.T) {
	var port any = LazyChat{Ref: &RuntimeRef{}}
	s, ok := port.(interface {
		SendOwnTo([32]byte, *chatpb.PersonalMessageProto, time.Duration) bool
	})
	if !ok {
		t.Fatal("a new device is never asked or answered about the history")
	}
	if s.SendOwnTo([32]byte{1}, &chatpb.PersonalMessageProto{Metadata: "x"}, time.Minute) {
		t.Fatal("sent before the runtime is there")
	}
}
