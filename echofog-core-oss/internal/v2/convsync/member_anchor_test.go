package convsync

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The record of a member names each anchor by node ID and handshake key; both go with the address, so
// that the sender can tell which card is that of the anchor.
func TestTheAddressOfAMemberNamesTheKeyOfEachAnchor(t *testing.T) {
	w := newMailWorld(t, 2)
	b := w.ms[1]
	first, second := bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{8}, 32)
	hs1, hs2 := bytes.Repeat([]byte{17}, 32), bytes.Repeat([]byte{18}, 32)
	seal, _ := b.inbox.Keys.Public()
	q := bytes.Repeat([]byte{3}, 16)
	reach, _, err := b.eng.Log().AppendReach(w.group, convlog.EncodeReachBodyExt([]byte("card"), make([]byte, convlog.ReachSecretLen),
		make([]byte, 32), uint64(w.now.Add(24*time.Hour).Unix()), convlog.ReachExt{
			Anchors: []*convlog.ReachAnchor{{Node: first, Hs: hs1, Card: []byte("card one")}, {Node: second, Hs: hs2}},
			Queue:   &convlog.ReachQueue{Anchor: second, Queue: q, NotAfter: uint64(w.now.Add(30 * 24 * time.Hour).Unix())},
			SealKey: seal,
		}))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.ms[0].eng.Log().Ingest(w.group, reach); err != nil {
		t.Fatal(err)
	}
	got := w.ms[0].eng.addresses(w.group)[b.pub].Queues
	if len(got) != 2 || got[0].Relay != [32]byte(second) || !bytes.Equal(got[0].HS, hs2) ||
		got[1].Relay != [32]byte(first) || !bytes.Equal(got[1].HS, hs1) || len(got[0].Offered) != 0 || string(got[1].Offered) != "card one" {
		t.Fatalf("queues %+v", got)
	}
}
