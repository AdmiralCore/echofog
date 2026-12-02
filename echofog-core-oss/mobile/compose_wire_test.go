package mobile

import (
	"slices"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// What direct paths need is in the configuration of the phone's runtime, as it is on the desktop
// (TestV2DesktopConfigWiresDirectPaths): the features, a punch socket of its own, and the rule that only
// a contact may learn the address.
func TestComposeGivesThePhoneTheDirectPathFields(t *testing.T) {
	var got node.Config
	old := onNodeConfig
	onNodeConfig = func(c *node.Config) { got = *c }
	defer func() { onNodeConfig = old }()

	startApp(t, t.TempDir(), newAppCallbacks(), &xorStore{}, "")
	defer func() { _ = Stop() }()

	if !slices.Contains(got.Features, uint32(frame.FeatureObservedAddr)) {
		t.Fatalf("features %v", got.Features)
	}
	if _, ok := got.PunchNet.(*node.PunchSocket); !ok {
		t.Fatalf("punch network %T", got.PunchNet)
	}
	if got.Direct.Peer == nil {
		t.Fatal("who may learn the address is not decided")
	}
	if got.Direct.Peer([32]byte{1}) {
		t.Fatal("a stranger may learn the address of the phone")
	}
}
