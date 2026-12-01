package node_test

import (
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// The applications list observed-addr: the node they dial tells them the address it sees them at.
func TestAppFeaturesGetTheObservedAddress(t *testing.T) {
	if got := node.AppFeatures(); !slices.Equal(got, []uint32{uint32(frame.FeatureObservedAddr)}) {
		t.Fatalf("application features %v, want observed-addr", got)
	}
	features := func(c *node.Config) { c.Features = node.AppFeatures() }
	w := newRelayWorldWith(t, features, nil)
	deadline := time.Now().Add(5 * time.Second)
	for node.ObserverOf(w.a.rt).Len() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("A was not told the address R sees it at")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A desktop asks the router for its listener's port; a phone and a server do not unless told to.
func TestDesktopProfileMapsPorts(t *testing.T) {
	if !node.DefaultProfile(node.PlatformDesktop).PortMapping {
		t.Error("the desktop profile has port mapping off")
	}
	if node.DefaultProfile(node.PlatformServer).PortMapping {
		t.Error("the server profile maps ports")
	}
}

// A listener on the loopback address is reached from this machine only: the router is not asked.
func TestLoopbackListenerIsNotMapped(t *testing.T) {
	g := &pcpRouter{}
	ln := newUDPListener(4430)
	ln.ip = "127.0.0.1"
	n := newTestNodeFull(t, cards.Visible, true, []carrier.Listener{ln}, nil, nil, func(c *node.Config) {
		c.Profile.PortMapping = true
		c.PortMap = g.config()
	})
	n.start(t)
	time.Sleep(100 * time.Millisecond)
	if g.mapped(4430, false) {
		t.Fatal("the router was asked to forward the port of a loopback listener")
	}
}
