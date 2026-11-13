package node

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/stretchr/testify/require"
)

// The tone is a member of the same metadata JSON object as a drawing (docs/protocol/v2/tones.md).
// The core never rewrites metadata: these tests guard that the tone reaches the log, comes back for
// reading, and that the facade passes the metadata string through byte for byte.

const toneShout = `{"tone":"shout"}`

func TestV2ToneReachesTheAppUnchanged(t *testing.T) {
	api, f := newMsgApi(t)
	m, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "привет", Metadata: toneShout})
	require.NoError(t, err)
	require.Equal(t, toneShout, f.sent.Metadata, "the tone reaches the app unchanged")
	require.Equal(t, toneShout, m.Metadata, "and comes back for reading")
	require.Equal(t, "привет", m.Text, "the text stays the truth an older client shows")

	tone, ok := chatpb.ToneOf(m.Metadata)
	require.True(t, ok)
	require.Equal(t, "shout", tone)
}

func TestV2ToneUnknownIsPlainTextAndNotAnError(t *testing.T) {
	api, f := newMsgApi(t)
	for _, meta := range []string{`{"tone":"opera"}`, `{"tone":7}`, `{"tone":null}`, `{"tone":"Shout"}`} {
		m, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "привет", Metadata: meta})
		require.NoError(t, err, meta)
		require.Equal(t, meta, f.sent.Metadata, meta)
		require.Equal(t, "привет", m.Text, meta)
		_, ok := chatpb.ToneOf(m.Metadata)
		require.False(t, ok, meta)
	}
}

// The metadata contract: what history holds comes back unchanged, and what the app sends reaches
// the log unchanged. This is not a forward or an import test: neither exists in the code yet
// (they come with MSG-IMPORT-1), and a forward or an import that copies the metadata string will
// keep the tone because of this contract.
func TestV2ToneMetadataIsCopiedByteForByte(t *testing.T) {
	api, f := newMsgApi(t)
	imported := convlog.Message{ID: eventAAA, Text: "привет", Metadata: toneShout, Kind: "text"}
	f.msgs = []convlog.Message{imported}

	// a message that came from elsewhere is read back with its metadata unchanged
	page, err := api.ChatHistory(ChatRef{Kind: "dm", ID: nodeBob}, "", 20)
	require.NoError(t, err)
	require.Len(t, page.Messages, 1)
	read := page.Messages[0]
	tone, ok := chatpb.ToneOf(read.Metadata)
	require.True(t, ok)
	require.Equal(t, "shout", tone)

	// a send copies the metadata as a whole, the caption may differ, the stored message is untouched
	m, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "переслано", Metadata: read.Metadata})
	require.NoError(t, err)
	require.Equal(t, toneShout, f.sent.Metadata)
	require.Equal(t, toneShout, m.Metadata)
	require.Equal(t, "привет", f.msgs[0].Text, "the earlier message is not changed")
	require.Equal(t, toneShout, f.msgs[0].Metadata)
}

func TestV2ToneSharesMetadataWithADrawing(t *testing.T) {
	api, f := newMsgApi(t)
	combined := `{"tone":"joy",` + strings.TrimPrefix(doodleMeta(t, &chatpb.Doodle{V: 1, Layer: 0}), "{")
	m, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "Рисунок", Metadata: combined})
	require.NoError(t, err)
	require.Equal(t, combined, f.sent.Metadata)
	require.Equal(t, combined, m.Metadata)

	tone, ok := chatpb.ToneOf(m.Metadata)
	require.True(t, ok)
	require.Equal(t, "joy", tone)
	d, ok, err := chatpb.ParseDoodleMetadata(m.Metadata)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 0, d.Layer, "the drawing is unchanged by the tone")
}
