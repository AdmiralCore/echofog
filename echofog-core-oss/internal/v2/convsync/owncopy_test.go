package convsync

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// What a device writes in a direct chat reaches the other devices of its account as a copy; they take it into their
// log as what it is, a message of the account to the contact.

type ownBox struct {
	got []*chatpb.PersonalMessageProto
}

func (o *ownBox) SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int {
	o.got = append(o.got, m)
	return 1
}

// secondDevice is an engine of the same account as m, with a log of its own.
func secondDevice(t *testing.T, c *cluster, m *member) *Engine {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	sk := secret.New(key)
	st, err := store.Open(store.Options{Dir: filepath.Join(t.TempDir(), "v2"), Key: sk})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.NewIDs(sk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ids.Close(); _ = st.Close(); sk.Destroy() })
	e, err := New(Config{
		Pub: m.a.pub, Sign: func(b []byte) ([]byte, error) { return ed25519.Sign(m.a.priv, b), nil },
		Store: st.Store("v2/convlog"), IDs: ids, Rules: rules{founder: m.a.id}, Net: port{c.n, m.a.node}, Dir: c.n,
		Now: func() time.Time { return c.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAMessageInADirectChatIsCopiedToTheOtherDevices(t *testing.T) {
	c := newCluster(t, 2, 0)
	a, b := c.members[0], c.members[1]
	box := &ownBox{}
	a.e.cfg.Own = box
	a2 := secondDevice(t, c, a)
	dm := a.e.DM(b.a.pub)
	raw, id, err := a.e.Log().AppendMessage(dm, "to b", 0, "", convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.e.Publish(context.Background(), dm, raw); err != nil {
		t.Fatal(err)
	}
	if len(box.got) != 1 {
		t.Fatalf("%d copies", len(box.got))
	}
	cp := box.got[0]
	if want := OwnCopyPrefix + hex.EncodeToString(b.a.node[:]); cp.GetMetadata() != want {
		t.Fatalf("metadata %q, want %q", cp.GetMetadata(), want)
	}
	a2.Receive(context.Background(), a.a.node, cp) // taken as a letter of a contact it is nothing: there is no chat with oneself
	if _, ok := a2.Log().Message(a2.DM(b.a.pub), id); ok {
		t.Fatal("an ordinary Receive stored a copy")
	}
	taken, err := a2.TakeOwn(context.Background(), cp)
	if !taken || err != nil {
		t.Fatalf("TakeOwn: %v %v", taken, err)
	}
	m, ok := a2.Log().Message(a2.DM(b.a.pub), id)
	if !ok || m.Text != "to b" {
		t.Fatalf("the other device has %+v %v", m, ok)
	}
	// an edit travels the same way
	edit, _, _ := a.e.Log().AppendEdit(dm, id, "to b!")
	_ = a.e.Publish(context.Background(), dm, edit)
	if len(box.got) != 2 {
		t.Fatalf("%d copies after the edit", len(box.got))
	}
	if taken, _ := a2.TakeOwn(context.Background(), box.got[1]); !taken {
		t.Fatal("the edit was not taken")
	}
	if m, _ := a2.Log().Message(a2.DM(b.a.pub), id); m.Text != "to b!" {
		t.Fatalf("after the edit: %q", m.Text)
	}
}

// A group is the business of its members, not of a copy.
func TestAGroupEventIsNotCopied(t *testing.T) {
	c := newCluster(t, 2, 2)
	c.rosterOf(2, nil)
	box := &ownBox{}
	c.members[0].e.cfg.Own = box
	c.say(0, "to the group")
	if len(box.got) != 0 {
		t.Fatalf("%d copies of a group event", len(box.got))
	}
}

// A copy says nothing that the log would not check: a chat that is not the account's with the contact it names, or an
// event nobody of the chat signed, is not taken.
func TestACopyThatDoesNotFitIsNotTaken(t *testing.T) {
	c := newCluster(t, 3, 0)
	a, b, x := c.members[0], c.members[1], c.members[2]
	a2 := secondDevice(t, c, a)
	box := &ownBox{}
	a.e.cfg.Own = box
	dm := a.e.DM(b.a.pub)
	raw, id, _ := a.e.Log().AppendMessage(dm, "to b", 0, "", convlog.EventID{}, convlog.EventID{})
	_ = a.e.Publish(context.Background(), dm, raw)
	// names another contact than the chat of the event
	wrong := &chatpb.PersonalMessageProto{ConvEvent: raw, Metadata: OwnCopyPrefix + hex.EncodeToString(x.a.node[:])}
	if taken, _ := a2.TakeOwn(context.Background(), wrong); !taken {
		t.Fatal("a copy is a copy even when it is refused")
	}
	if _, ok := a2.Log().Message(a2.DM(b.a.pub), id); ok {
		t.Fatal("an event of another chat was taken")
	}
	// an event signed by a stranger to the chat
	sraw, sid, _ := x.e.Log().AppendMessage(x.e.DM(a.a.pub), "forged", 0, "", convlog.EventID{}, convlog.EventID{})
	forged := &chatpb.PersonalMessageProto{ConvEvent: sraw, Metadata: OwnCopyPrefix + hex.EncodeToString(x.a.node[:])}
	_, _ = a2.TakeOwn(context.Background(), forged)
	if _, ok := a2.Log().Message(a2.DM(b.a.pub), sid); ok {
		t.Fatal("an event of a stranger was taken")
	}
	// not a copy at all
	if taken, _ := a2.TakeOwn(context.Background(), &chatpb.PersonalMessageProto{Text: "hi"}); taken {
		t.Fatal("a letter was taken as a copy")
	}
}
