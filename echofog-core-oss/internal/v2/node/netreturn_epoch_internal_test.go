package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// A path opened before the change of the network fails after it: that says nothing about the
// network that is there now. The failure of a path opened after it counts as ever.
func TestAFailedPathCountsOnlyOnTheNetworkItWasOpenedOn(t *testing.T) {
	t.Parallel()
	var sid [16]byte
	sid[0] = 9
	for _, tc := range []struct {
		name           string
		changed, pause bool
	}{
		{"the network stayed", false, true},
		{"the network changed", true, false},
	} {
		r, pair := runtimeWithPair(&fakeClock{now: time.Unix(1_800_000_000, 0)}, sid)
		r.pathPairs[pathKey{sid: sid, id: 0}] = boundPair{pair: pair, epoch: r.policy.Epoch()}
		if tc.changed {
			r.policy.Forgive()
		}
		r.pathFailed(mux.PathFailure{SID: sid, PathID: 0, Cause: mux.ErrPathFailed})
		if _, paused := r.policy.Backoff(pair); paused != tc.pause {
			t.Errorf("%s: the pair paused %v, want %v", tc.name, paused, tc.pause)
		}
	}
}
