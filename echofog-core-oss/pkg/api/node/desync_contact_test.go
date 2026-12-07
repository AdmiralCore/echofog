package node

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/keys"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/stretchr/testify/require"
)

// threeUnopened sends b three letters of a's own account, over a session of a's, that b cannot open.
func threeUnopened(t *testing.T, a, b *v2Peer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var ik keys.AKey
	var sealKEM []byte
	var card *objects.Card
	for _, rec := range b.rt.OwnRecords() {
		if p, err := objects.VerifyPrekeys(rec, time.Now()); err == nil {
			sealKEM = p.Body.GetSealKem()
			ik, err = keys.ParseKind(p.Body.GetIk(), keys.X25519)
			require.NoError(t, err)
		}
		if c, err := objects.VerifyCard(rec, time.Now()); err == nil {
			card = c
		}
	}
	pair := memcarrier.NewQUIC()
	a.trackPair(pair)
	b.queue().ch <- pair.Server
	_, st, err := a.rt.Open(ctx, b.rt.Self().DeviceID, service.Chat, v2node.DialOpt{Card: card, Carrier: pair.Client})
	require.NoError(t, err)
	defer st.Close()
	for i := 0; i < 3; i++ {
		id := make([]byte, 16)
		_, _ = rand.Read(id)
		inner, err := objects.Marshal(&chatpb.Inner{Sender: a.rt.Self().Account, Device: a.rt.Self().Device.Public(), Id: id,
			Time: uint64(time.Now().Unix()), Ratchet: []byte("some ratchet bytes of enough length to parse....")})
		require.NoError(t, err)
		env, err := chatcrypto.SealEnvelope([32]byte(b.rt.Self().NodeID), [32]byte(ik.Key()), sealKEM, inner)
		require.NoError(t, err)
		body, err := objects.Marshal(&chatpb.Deliver{Req: uint64(i + 1), Envelope: env})
		require.NoError(t, err)
		require.NoError(t, st.WriteFrame(0x40, 0, body))
		_, err = st.ReadFrame()
		require.NoError(t, err)
	}
}

// Somebody who is not a contact cannot make the app start a session with them; a contact's lost session is.
func TestOnlyAContactCanMakeTheAppStartASessionAnew(t *testing.T) {
	a, b := newV2Pair(t)
	before := b.rt.Chat().Stats().Outbox
	threeUnopened(t, a, b)
	require.Equal(t, before, b.rt.Chat().Stats().Outbox, "a stranger's letters queued something")

	c, d := newV2Pair(t)
	befriend(t, c, d)
	eventually(t, "nothing waits", func() bool { return d.rt.Chat().Stats().Outbox == 0 })
	threeUnopened(t, c, d)
	require.NotZero(t, d.rt.Chat().Stats().Outbox, "a contact's lost session is started anew")
}
