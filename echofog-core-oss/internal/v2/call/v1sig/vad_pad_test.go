package v1sig_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/v2/call/v1sig"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The padded indicator of a constant voice is one size on call/2 whatever it says.
func TestVADStateOfAConstantVoiceIsOneSize(t *testing.T) {
	id := types.PeerID{1}
	size := func(speaking bool, db float32, pad string) int {
		payload, err := json.Marshal(signaling.VADPayload{Speaker: id, Speaking: speaking, AudioDb: db, Pad: pad})
		require.NoError(t, err)
		env, err := json.Marshal(signaling.CallSignalEnvelope{Action: signaling.ActionVADState, CallID: "c", Sender: id, Payload: payload})
		require.NoError(t, err)
		m, err := v1sig.ToPB(env)
		require.NoError(t, err)
		return proto.Size(m.GetVad())
	}
	want := size(false, 0, "0")
	for _, speaking := range []bool{false, true} {
		for _, db := range []float32{0, -30, -127, math.SmallestNonzeroFloat32, -math.MaxFloat32} {
			require.Equal(t, want, size(speaking, db, "0"), "speaking %v, %v dB", speaking, db)
		}
	}
	require.Less(t, size(false, 0, ""), want, "saving traffic: no padding")
}
