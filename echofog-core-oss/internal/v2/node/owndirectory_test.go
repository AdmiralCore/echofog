package node_test

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// memDir keeps records as a DHT node does: verified, the highest number of each signer.
type memDir struct {
	mu   sync.Mutex
	recs map[[32]byte]*objects.Envelope
}

func (d *memDir) Publish(raw []byte) error {
	env, err := objects.Verify(raw, time.Now())
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.recs == nil {
		d.recs = map[[32]byte]*objects.Envelope{}
	}
	if old := d.recs[env.SignerID()]; old == nil || old.Seq < env.Seq {
		d.recs[env.SignerID()] = env
	}
	return nil
}

func (d *memDir) Get(_ context.Context, label string, signer [32]byte) (*objects.Envelope, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if env := d.recs[signer]; env != nil && env.Label == label {
		return env, nil
	}
	return nil, errors.New("no record")
}

func (d *memDir) len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.recs)
}

// elsewhere is the card of the device as it was before its anchors moved: its queue is not there any more.
func elsewhere(t *testing.T, of *mailNode, card []byte) []byte {
	t.Helper()
	read, err := devlink.OpenDeviceCard(card)
	if err != nil {
		t.Fatal(err)
	}
	li := &chatpb.LinkIntro{}
	if err := proto.Unmarshal(read.Intro, li); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(li.Queue.Queue); err != nil {
		t.Fatal(err)
	}
	intro, err := proto.Marshal(li)
	if err != nil {
		t.Fatal(err)
	}
	old, err := devlink.SealDeviceCard(of.device.Sign, of.device.Public(), read.Seq-1, intro)
	if err != nil {
		t.Fatal(err)
	}
	return old
}

// Both were silent so long that neither queue the other knows is there: they find each other by the records.
func TestDevicesThatLostEachOtherMeetThroughTheDirectory(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	dir := &memDir{}
	for _, n := range []*mailNode{a, b} {
		t.Cleanup(node.SetOwnDirectoryForTest(n.rt, dir))
	}
	pump(t, "the records of both", a, b, func() bool { return dir.len() == 2 })
	for _, p := range [][2]*mailNode{{a, b}, {b, a}} {
		n, other := p[0], p[1]
		old := elsewhere(t, other, node.OwnCardForTest(n.rt, other.device.ID()))
		if err := node.KeepOwnCardForTest(n.rt, other.device.ID(), old); err != nil {
			t.Fatal(err)
		}
	}
	for n, text := range map[*mailNode]string{a: "from the main one", b: "from the linked one"} {
		if sent := n.rt.Chat().SendOwn(&chatpb.PersonalMessageProto{Metadata: "test", Text: text}, time.Hour); sent != 1 {
			t.Fatalf("%d devices queued", sent)
		}
	}
	has := func(n *mailNode, text string) bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		return slices.Contains(n.texts, text)
	}
	pump(t, "the letters", a, b, func() bool { return has(b, "from the main one") && has(a, "from the linked one") })
}

func TestACardIsMadeAnewEveryWeekAndSentToTheOthers(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	was := node.OwnCardSeqForTest(b.rt, a.device.ID())
	if err := node.AgeOwnCardForTest(a.rt, 8*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	pump(t, "the newer card", a, b, func() bool { return node.OwnCardSeqForTest(b.rt, a.device.ID()) > was })
}

// Among the devices of the list the main one may be changed by one of them.
func TestTheMainDeviceIsChangedByADeviceOfTheList(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	b.rt.SetCaughtUpCheck(func() bool { return true })
	if err := b.rt.MakeDevicePrimary(); err != nil {
		t.Fatal(err)
	}
	if err := a.rt.AddOwnDeviceListForTest(listOf(t, b.testNode).Env.Raw); err != nil {
		t.Fatal(err)
	}
	if a.rt.DeviceRole().Primary {
		t.Fatal("the switch of the main device was not taken")
	}
}
