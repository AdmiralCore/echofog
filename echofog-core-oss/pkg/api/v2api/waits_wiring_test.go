package v2api

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// 1033 (accept): the engine tells of a letter that waits for the address of its recipient; the stack must pass that on
// to the delivery states, or the window never says "waiting".
func TestTheEngineIsWiredToTheWaitingStatesOfTheStack(t *testing.T) {
	h := newHost(t, nil)
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	waits, waited := c.Convs.WaitHooks()
	if waits == nil || waited == nil {
		t.Fatal("the engine tells nobody of a waiting letter")
	}
	waits([32]byte{1}, "e1")
	if got, _ := c.States.StateOf("e1"); got != app.StateAwaiting {
		t.Fatalf("after the wait began the state is %q", got)
	}
	waited([32]byte{1}, "e1", true)
	if got, _ := c.States.StateOf("e1"); got != app.StateRelayed {
		t.Fatalf("after the letter went the state is %q", got)
	}
}
