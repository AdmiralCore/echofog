package app_test

import (
	"slices"
	"sync"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// chatPairConfig changes the configuration of the nodes newChatPair makes.
var chatPairConfig func(*app.Config)

type greetRuntime struct {
	*fakeRuntime
	mu      sync.Mutex
	greeted []node.NodeID
}

func (r *greetRuntime) GreetContact(account node.NodeID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.greeted = append(r.greeted, account)
}

func (r *greetRuntime) told(account [32]byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(r.greeted, node.NodeID(account))
}

// The node is told of a contact the user adds by a link and of a stranger the user accepts: what it
// holds back until then (a pass, the addresses) it may give now.
func TestTheNodeIsToldOfANewContact(t *testing.T) {
	var all []*greetRuntime
	chatPairConfig = func(c *app.Config) {
		r := &greetRuntime{fakeRuntime: c.Runtime.(*fakeRuntime)}
		all = append(all, r)
		c.Runtime = r
	}
	t.Cleanup(func() { chatPairConfig = nil })
	_, a, b := strangerWrites(t) // a adds b by a link and writes
	if !all[0].told(b.node) {
		t.Fatal("the node of a was not told of the contact added by a link")
	}
	if all[1].told(a.node) {
		t.Fatal("the node of b was told of a stranger")
	}
	if err := b.app.AcceptRequest(a.nodeHex(), ""); err != nil {
		t.Fatalf("AcceptRequest: %v", err)
	}
	if !all[1].told(a.node) {
		t.Fatal("the node of b was not told of the request accepted")
	}
}
