package app

import (
	"bytes"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

type mailRT struct{ spaceRuntime }

func (mailRT) SpaceMail(string) ([]objects.Anchor, *chatpb.QueueRef, []byte, []byte) {
	a, b := objects.Anchor{}, objects.Anchor{}
	a.Node[0], a.HS[0], b.Node[0], b.HS[0] = 1, 2, 3, 4
	return []objects.Anchor{a, b}, &chatpb.QueueRef{Anchor: a.Node[:], Queue: bytes.Repeat([]byte{5}, 16), NotAfter: 1_900_000_000},
		bytes.Repeat([]byte{6}, 32), bytes.Repeat([]byte{7}, convlog.MemberKEMLen)
}
func (mailRT) CloseSpaceQueue(string) error { return nil }

// A record with two anchors, a queue and the sealing key stays within the bound of a record, with
// the largest card that leaves room for them; a larger card goes without the mail part.
func TestTheRecordOfASpaceCarriesTheMailPartWithinItsBound(t *testing.T) {
	ext, kem := spaceMailOf(mailRT{}, "g")
	if len(kem) != convlog.MemberKEMLen || len(ext.Anchors) != 2 || ext.Queue == nil || len(ext.SealKey) != 32 {
		t.Fatalf("the mail part: %d anchors, %d key", len(ext.Anchors), len(kem))
	}
	way := node.GroupWay{Card: bytes.Repeat([]byte{1}, 760), Secret: bytes.Repeat([]byte{2}, 16), NotAfter: 1_900_000_000}
	body := reachBody(way, ext)
	var got convlog.ReachBody
	if len(body) > 1152 || proto.Unmarshal(body, &got) != nil || len(got.Anchors) != 2 || got.SpaceQueue == nil {
		t.Fatalf("%d bytes, %d anchors", len(body), len(got.Anchors))
	}
	kept := convlog.Reach{Anchors: []convlog.ReachMail{{Node: ext.Anchors[0].Node, HS: ext.Anchors[0].Hs}, {Node: ext.Anchors[1].Node, HS: ext.Anchors[1].Hs}},
		Queue: &convlog.ReachBox{Anchor: ext.Queue.Anchor, Queue: ext.Queue.Queue, NotAfter: ext.Queue.NotAfter}, SealKey: ext.SealKey}
	if !sameMail(kept, body) {
		t.Fatal("the same mail part reads as another")
	}
	kept.Queue.NotAfter++
	if sameMail(kept, body) {
		t.Fatal("a rotated queue reads as the same")
	}
	way.Card = bytes.Repeat([]byte{1}, convlog.MaxReachCard)
	if b := reachBody(way, ext); len(b) > 1152 || proto.Unmarshal(b, &got) != nil || len(got.Anchors) != 0 {
		t.Fatalf("a card without room: %d bytes, %d anchors", len(b), len(got.Anchors))
	}
}
