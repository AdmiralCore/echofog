package app_test

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// spaceFake is a node without a listener as the app sees it: it hands out a group pass per space,
// replaced by a rotation, and knows whose card is whose.
type spaceFake struct {
	*fakeRuntime
	self [32]byte

	mu      sync.Mutex
	version map[string]byte
	rotated []string
	closed  [][32]byte
	links   int
	linkErr error
	addErr  error // what AddLinkWay answers
	forgot  [][32]byte
	ways    node.SpaceWays
}

func (f *spaceFake) ReachOnly() bool               { return true }
func (f *spaceFake) HasEntry() bool                { return true }
func (f *spaceFake) SetSpaceWays(w node.SpaceWays) { f.ways = w }
func (f *spaceFake) OnSessionUp(func(node.NodeID)) {}
func (f *spaceFake) RetryChat(*node.NodeID)        {}
func (f *spaceFake) GreetContact(node.NodeID)      {}

func (f *spaceFake) secret(space string) []byte {
	b := bytes.Repeat([]byte{f.self[0]}, 16)
	b[1] = f.version[space]
	return b
}

func (f *spaceFake) GroupWay(_ context.Context, space string) (node.GroupWay, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return node.GroupWay{Card: append([]byte("card of "), f.self[:]...), Secret: f.secret(space), Relay: node.NodeID{1},
		NotAfter: uint64(testNow.Add(30 * 24 * time.Hour).Unix())}, nil
}

func (f *spaceFake) RotateGroupPass(space string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.version == nil {
		f.version = map[string]byte{}
	}
	f.version[space]++
	f.rotated = append(f.rotated, space)
	return nil
}

func (f *spaceFake) CloseSpaceSessions(_ string, account node.NodeID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, account)
}

func (f *spaceFake) ForgetNewcomer(account node.NodeID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgot = append(f.forgot, account)
}

func (f *spaceFake) setLinkErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linkErr = err
}

func (f *spaceFake) failing() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.linkErr
}

func (f *spaceFake) LinkWay(context.Context, uint32, time.Duration) ([]byte, []byte, error) {
	if err := f.failing(); err != nil {
		return nil, nil, err
	}
	return append([]byte("card of "), f.self[:]...), bytes.Repeat([]byte{f.self[0]}, 16), nil
}
func (f *spaceFake) AddLinkWay([]byte, []byte, node.NodeID) error { return f.addErr }
func (f *spaceFake) RevokeLinkWay(context.Context, []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.links++
}

func (f *spaceFake) linkRevoked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.links
}

// LearnReachCard: in the fake a card names its account, which is also its device.
func (f *spaceFake) LearnReachCard(card, _ []byte, account node.NodeID) (node.DeviceID, error) {
	if !bytes.Equal(card, append([]byte("card of "), account[:]...)) {
		return node.DeviceID{}, context.Canceled
	}
	return node.DeviceID(account), nil
}

func (f *spaceFake) counts() (rotations, closed int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.rotated), len(f.closed)
}

// Members of a space publish how they are reached and learn each other's way; a member who was
// removed is no way any more, its sessions by the space end, and the others replace their secret
// (drafts/reach-card.md §7.2, T11).
func TestReachSpaceRecordsAndRemoval(t *testing.T) {
	fakes := map[*app.App]*spaceFake{}
	var all []*spaceFake
	groupWorldConfig = func(c *app.Config) {
		f := &spaceFake{fakeRuntime: c.Runtime.(*fakeRuntime), self: c.Self}
		all = append(all, f)
		c.Runtime = f
	}
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	for i, n := range ns {
		fakes[n.app] = all[i]
	}
	ctx := context.Background()
	pass := func() {
		for i := 0; i < 2; i++ {
			for _, n := range ns {
				n.app.RefreshSpacesForTest(ctx)
			}
			w.drain()
		}
	}
	pass()

	got, ok := bob.app.Way(carol.node)
	if !ok || got[0] != carol.node[0] {
		t.Fatalf("bob has no way to carol: %v %v", ok, got)
	}
	if !bob.app.Member(id, carol.node) || bob.app.Member(id, [32]byte{9, 9}) || bob.app.Member("another", carol.node) {
		t.Fatal("membership of the space is wrong")
	}
	before := fakes[bob.app].secret(id)

	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), false); err != nil {
		t.Fatalf("remove: %v", err)
	}
	w.drain()
	if _, ok := bob.app.Way(carol.node); ok {
		t.Fatal("the record of a removed member is still used")
	}
	if bob.app.Member(id, carol.node) {
		t.Fatal("a removed member would still be admitted by the group pass")
	}
	if _, closed := fakes[bob.app].counts(); closed != 1 {
		t.Fatalf("%d sessions of the space closed, want those of carol", closed)
	}
	pass()
	if rotations, _ := fakes[bob.app].counts(); rotations != 1 {
		t.Fatalf("%d rotations after one removal", rotations)
	}
	// the new secret is in the log, for the others
	got, ok = alice.app.Way(bob.node)
	if !ok || bytes.Equal(got, before) {
		t.Fatalf("the others do not see bob's new secret: %v %x", ok, got)
	}
	// our own removal revokes our pass at once
	if err := bob.app.LeaveGroup(ctx, id); err != nil {
		t.Fatalf("leave: %v", err)
	}
	w.drain()
	if rotations, _ := fakes[bob.app].counts(); rotations < 2 {
		t.Fatal("leaving did not revoke our own pass")
	}
}
