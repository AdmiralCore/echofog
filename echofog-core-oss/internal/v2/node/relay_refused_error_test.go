package node_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/relay"
)

// A dial with no direct way goes through a relay; when the relay refuses, the error says what both
// ways met, the journal is told the relay's reason and the status counts it for the report.
func TestARefusalOfTheRelayIsInTheErrorOfTheDial(t *testing.T) {
	t.Parallel()
	w := newAskWorld(t, askOpts{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// b has registered nothing a may call it by: the relay answers "unavailable".
	_, _, err := w.a.rt.Session(ctx, w.b.id.DeviceID, node.DialOpt{Card: w.b.peerCard(t)})
	var refused *relay.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("the error does not carry the refusal of the relay: %v", err)
	}
	if !errors.Is(err, carrier.ErrNeedRelay) {
		t.Fatalf("the error of the direct way is lost: %v", err)
	}
	if !strings.Contains(err.Error(), "relay: refused: unavailable") {
		t.Fatalf("the text does not say why: %v", err)
	}
	if got := node.DialFailureClass(err); got != "relay-refused" {
		t.Fatalf("class = %q, want relay-refused", got)
	}
	got := w.a.rt.Status().RelayFailed
	if len(got) != 1 || got[0].Reason != "unavailable" || got[0].Peers != 1 {
		t.Fatalf("the status: %+v", got)
	}
}
