package media

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// moving is a transport whose datagram floor changes while the call runs (a peer on a narrower
// path joins, a path goes away).
type moving struct{ floor atomic.Int64 }

func (m *moving) SendRawFrame(types.PeerID, transport.Kind, []byte) error        { return nil }
func (m *moving) SendUnreliableFrame(types.PeerID, transport.Kind, []byte) error { return nil }
func (m *moving) DatagramFloor() int                                              { return int(m.floor.Load()) }

// The fragments of a unit follow the floor the transport reports at the time of sealing, not the one
// it reported when the dispatcher was made (STREAM-FIX-1, finding F1).
func TestFragmentsFollowAFloorThatChanges(t *testing.T) {
	key := newKey(t)
	id := strings.Repeat("s", MaxStreamIDLen)
	payload := make([]byte, 2100) // two near-full fragments on a 1232 floor
	m := &moving{}
	m.floor.Store(1232)
	d := NewMediaDispatcher(pid(1), m, nil, nil)
	require.NoError(t, d.SetRoomKey(key))
	for _, floor := range []int{1232, 1060, 900, 1232} {
		m.floor.Store(int64(floor))
		frags, err := d.seal(FrameVideo, id, 1, payload, 0)
		require.NoError(t, err)
		require.NotEmpty(t, frags)
		for i, f := range frags {
			if len(f) > floor {
				t.Fatalf("floor %d: fragment %d is %d bytes", floor, i, len(f))
			}
		}
	}
}
