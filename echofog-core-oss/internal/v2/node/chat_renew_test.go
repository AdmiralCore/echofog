package node_test

import (
	"crypto/rand"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Three letters of the session's own account that do not open start the session anew for a contact alone: the node
// hands the chat service both who is on the session and who is a contact.
func TestChatStartsASessionAnewForAContactAlone(t *testing.T) {
	for _, contact := range []bool{true, false} {
		queue := newCarrierQueue()
		a := chatNode(t, cards.Hidden, nil)
		b := newTestNodeWith(t, cards.Visible, true, []carrier.Listener{queue}, nil, func(c *node.Config) {
			c.Chat = true
			c.ChatIsContact = func(n [32]byte) bool { return contact && n == [32]byte(a.id.NodeID) }
		})
		b.start(t)
		a.start(t)
		st, err := openChat(t, a, b, queue)
		if err != nil {
			t.Fatalf("Open chat: %v", err)
		}
		pk, _ := ownPrekeys(t, b)
		ik, err := keys.ParseKind(pk.Body.GetIk(), keys.X25519)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			id := make([]byte, 16)
			_, _ = rand.Read(id)
			inner, err := objects.Marshal(&chatpb.Inner{Sender: a.account.Public(), Device: a.device.Public(), Id: id,
				Time: 1_800_000_000, Ratchet: []byte("some ratchet bytes of enough length to parse....")})
			if err != nil {
				t.Fatal(err)
			}
			env, err := chatcrypto.SealEnvelope([32]byte(b.id.NodeID), [32]byte(ik.Key()), pk.Body.GetSealKem(), inner)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := objects.Marshal(&chatpb.Deliver{Req: uint64(i + 1), Envelope: env})
			ask(t, st, 0x40, body)
		}
		_ = st.Close()
		want := 0
		if contact {
			want = 1
		}
		if got := b.rt.Chat().Stats().Outbox; got != want {
			t.Fatalf("contact %v: %d letters queued, want %d", contact, got, want)
		}
	}
}
