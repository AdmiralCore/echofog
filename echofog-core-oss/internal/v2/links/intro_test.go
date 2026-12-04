package links_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	opb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/store"
	"google.golang.org/protobuf/proto"
)

func prekeysOf(t *testing.T, device *identity.Device) []byte {
	t.Helper()
	key := secret.New(bytes.Repeat([]byte{9}, 32))
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: key})
	if err != nil {
		t.Fatal(err)
	}
	ids, err := store.NewIDs(key)
	if err != nil {
		t.Fatal(err)
	}
	c, err := chatcrypto.New(chatcrypto.Config{Device: device, Store: st.Store, IDs: ids, Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); ids.Close(); _ = st.Close(); key.Destroy() })
	raw, err := c.Prekeys()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// introFor is a link intro of an account; its prekeys are of the account device.
func introFor(t *testing.T, account *identity.Account, device *identity.Device) *chatpb.LinkIntro {
	t.Helper()
	devices, err := account.SealSingleDeviceList(device, 1, testNow)
	if err != nil {
		t.Fatal(err)
	}
	a := objects.Anchor{Operator: objects.OperatorOurs, Addrs: []*opb.Addr{{Suite: 1, Host: "192.0.2.1", Port: 4430, Mask: 1}}}
	a.Node[0], a.HS[0], a.MaskKey[0] = 7, 8, 9
	var anchors []byte
	err = account.WithSigner(func(s *keys.Signer) (err error) {
		anchors, err = objects.SealAnchors(s, 1, uint64(testNow.Add(20*24*time.Hour).Unix()), []objects.Anchor{a})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return &chatpb.LinkIntro{Devices: devices, Prekeys: prekeysOf(t, device), Anchors: anchors,
		Queue: &chatpb.QueueRef{Anchor: a.Node[:], Queue: bytes.Repeat([]byte{5}, 16), Role: chatpb.QueueRole_QUEUE_ROLE_LINK,
			NotAfter: uint64(testNow.Add(24 * time.Hour).Unix())}}
}

func TestOpenChecksTheIntroAgainstTheCard(t *testing.T) {
	r := newRig(t, cards.Visible)
	plain := mustContact(t, r.service(t, nil))
	l, err := objects.ParseLink(plain.URL)
	if err != nil {
		t.Fatal(err)
	}
	with := func(in *chatpb.LinkIntro) string {
		t.Helper()
		raw, err := proto.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		s, err := objects.EncodeLinkIntro(l.Card, nil, nil, raw)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	p, err := links.Open(with(introFor(t, r.account, r.device)), testNow)
	if err != nil || p.Intro.GetQueue().GetQueue()[0] != 5 {
		t.Fatalf("a link with an intro of its owner: %v", err)
	}
	other, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Destroy()
	foreign := introFor(t, other.Account, other.Device)
	for name, spoil := range map[string]func(*chatpb.LinkIntro){
		"devices of another account": func(in *chatpb.LinkIntro) { in.Devices = foreign.Devices },
		"prekeys of another device":  func(in *chatpb.LinkIntro) { in.Prekeys = foreign.Prekeys },
		"anchors of another account": func(in *chatpb.LinkIntro) { in.Anchors = foreign.Anchors },
		"a queue on no anchor":       func(in *chatpb.LinkIntro) { in.Queue.Anchor = bytes.Repeat([]byte{1}, 32) },
		"a private queue":            func(in *chatpb.LinkIntro) { in.Queue.Role = chatpb.QueueRole_QUEUE_ROLE_PRIVATE },
	} {
		in := introFor(t, r.account, r.device)
		spoil(in)
		if _, err := links.Open(with(in), testNow); !errors.Is(err, links.ErrMismatch) {
			t.Errorf("%s: %v, want ErrMismatch", name, err)
		}
	}
}
