package app

import (
	"fmt"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// One who wrote by the public link is no contact yet: the call does not ring, but it is seen as a missed one, once
// a minute, unless nobody may call.
func TestACallOfANewOneByLinkIsAMissedOneAndSilent(t *testing.T) {
	g := newRingRig(t)
	g.r.cfg.ByLink = func(n [32]byte) bool { return n == asking }
	for i, who := range []string{"", "contacts", "everyone"} {
		g.who = who
		g.r.Handle(asking, signal(fmt.Sprint("call_", i), chatpb.CallKind_CALL_KIND_INVITE), g.now)
		g.r.Handle(asking, signal(fmt.Sprint("again_", i), chatpb.CallKind_CALL_KIND_INVITE), g.now)
		g.now = g.now.Add(time.Minute)
	}
	if got := g.states(); got != "missed,missed,missed" || g.kinds() != "" {
		t.Fatalf("%q, answered %q", got, g.kinds())
	}
	g.who = "nobody"
	before := g.r.Strangers()
	g.r.Handle(asking, signal("call_n", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	if got := g.states(); got != "missed,missed,missed" || g.r.Strangers() != before+1 {
		t.Fatalf("with nobody: %q, counted %d", got, g.r.Strangers()-before)
	}
}
