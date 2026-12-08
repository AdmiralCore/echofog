package node

import (
	"encoding/json"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/stretchr/testify/require"
)

// TestReactionTimesSurviveTheNameMapping guards docs/protocol/v2/combos.md §1: the frontend counts
// a burst from the people and the time of each reaction, so renaming the people to node ids must
// keep the times aligned with them.
func TestReactionTimesSurviveTheNameMapping(t *testing.T) {
	var r convlog.Reaction
	require.NoError(t, json.Unmarshal([]byte(`{"emoji":"🔥","count":2,"by":["`+peerBob+`","`+peerMe+`"],"at":[1000,2000]}`), &r))
	b := v2api.NewMsgBackend(&fakeMsg{msgs: []convlog.Message{{ID: eventAAA, Reactions: []convlog.Reaction{r}}}})
	page, err := b.ChatHistory(ChatRef{Kind: "dm", ID: peerBob}, "", 10)
	require.NoError(t, err)
	m := page.Messages[0]
	require.Equal(t, []string{nodeBob, nodeMe}, m.Reactions[0].By)
	blob, err := json.Marshal(m.Reactions[0])
	require.NoError(t, err)
	require.Contains(t, string(blob), `"at":[1000,2000]`)
}
