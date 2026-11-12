package node

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/stretchr/testify/require"
)

// doodleMeta builds metadata for a layer with one short stroke; tests vary the fields they care
// about.
func doodleMeta(t *testing.T, d *chatpb.Doodle) string {
	t.Helper()
	if d.Strokes == nil && d.Ref == nil {
		d.Strokes = []chatpb.DoodleStroke{{T: 0, W: 6, C: 2, Tool: "pen",
			P: chatpb.EncodeDoodlePoints([]chatpb.DoodlePoint{{T: 0, X: 10, Y: 10, Pressure: 128}, {T: 40, X: 120, Y: 210, Pressure: 128}})}}
	}
	raw, err := json.Marshal(struct {
		Doodle *chatpb.Doodle `json:"doodle"`
	}{d})
	require.NoError(t, err)
	return string(raw)
}

func TestV2DoodleLayerDoesNotChangeTheOriginal(t *testing.T) {
	api, f := newMsgApi(t)
	rootMeta := doodleMeta(t, &chatpb.Doodle{V: chatpb.DoodleVersion, Layer: 0})
	f.msgs = []convlog.Message{{ID: eventAAA, Text: "Рисунок", Metadata: rootMeta, Kind: "text"}}

	layerMeta := doodleMeta(t, &chatpb.Doodle{V: chatpb.DoodleVersion, Base: eventAAA, Layer: 1})
	m, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "Рисунок", Metadata: layerMeta})
	require.NoError(t, err)
	require.Equal(t, layerMeta, f.sent.Metadata, "the layer reaches the app unchanged")
	require.Equal(t, layerMeta, m.Metadata, "and comes back for reading")
	require.Equal(t, rootMeta, f.msgs[0].Metadata, "the original message is untouched")
	parsed, ok, err := chatpb.ParseDoodleMetadata(m.Metadata)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, 1, parsed.Layer)
	require.Equal(t, eventAAA, parsed.Base)
}

func TestV2DoodleUnknownMetadataIsPlainText(t *testing.T) {
	api, f := newMsgApi(t)
	for _, meta := range []string{"", `{"tone":"shout"}`, `fogcall2:{"v":1}`, "just words"} {
		m, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "привет", Metadata: meta})
		require.NoError(t, err, meta)
		require.Equal(t, meta, f.sent.Metadata)
		require.Equal(t, "привет", m.Text)
	}
}

func TestV2DoodleLimitsRefuseToSend(t *testing.T) {
	manyPoints := make([]chatpb.DoodlePoint, chatpb.DoodleMaxStrokePoint+1)
	for i := range manyPoints {
		manyPoints[i] = chatpb.DoodlePoint{T: int64(i), X: i % chatpb.DoodleGridW, Y: 1, Pressure: 128}
	}
	cases := map[string]string{
		"too many points": doodleMeta(t, &chatpb.Doodle{V: 1, Layer: 0, Strokes: []chatpb.DoodleStroke{{
			T: 0, W: 4, C: 1, P: chatpb.EncodeDoodlePoints(manyPoints)}}}),
		"layer above the limit": doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: chatpb.DoodleMaxLayers}),
		"unknown version":       doodleMeta(t, &chatpb.Doodle{V: 2, Layer: 0}),
		"too large":             `{"doodle":{"v":1,"layer":0,"strokes":[]},"pad":"` + strings.Repeat("x", chatpb.DoodleMaxMeta) + `"}`,
	}
	for name, meta := range cases {
		t.Run(name, func(t *testing.T) {
			api, f := newMsgApi(t)
			f.msgs = []convlog.Message{{ID: eventAAA, Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Layer: 0})}}
			_, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "Рисунок", Metadata: meta})
			require.Error(t, err)
			require.Empty(t, f.sent.Text, "nothing was handed to the app")
		})
	}
}

func TestV2DoodleLayerNeedsTheOriginal(t *testing.T) {
	api, f := newMsgApi(t) // no history at all: the base is unknown
	_, err := api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "Рисунок",
		Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: 1})})
	require.Error(t, err)
	require.Empty(t, f.sent.Text)

	// the base exists but is an ordinary text message, not a drawing
	api, f = newMsgApi(t)
	f.msgs = []convlog.Message{{ID: eventAAA, Text: "просто текст"}}
	_, err = api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "Рисунок",
		Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: 1})})
	require.Error(t, err)
	require.Empty(t, f.sent.Text)

	// the base is itself a layer: an edit names the original, not another edit
	api, f = newMsgApi(t)
	f.msgs = []convlog.Message{{ID: eventAAA, Text: "Рисунок",
		Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: strings.Repeat("b2", 16), Layer: 1})}}
	_, err = api.ChatSend(ChatRef{Kind: "dm", ID: nodeBob}, SendRequest{Text: "Рисунок",
		Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: 2})})
	require.Error(t, err)
	require.Empty(t, f.sent.Text)
}

func TestV2DoodleLayerOrderIsTheSameOnTwoReads(t *testing.T) {
	api, f := newMsgApi(t)
	rootMeta := doodleMeta(t, &chatpb.Doodle{V: 1, Layer: 0})
	f.msgs = []convlog.Message{
		{ID: "c3" + strings.Repeat("0", 30), Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: 2})},
		{ID: eventAAA, Metadata: rootMeta},
		{ID: "c1" + strings.Repeat("0", 30), Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: 1})},
		{ID: "c2" + strings.Repeat("0", 30), Metadata: doodleMeta(t, &chatpb.Doodle{V: 1, Base: eventAAA, Layer: 2})},
	}
	read := func() []chatpb.DoodleLayer {
		page, err := api.ChatHistory(ChatRef{Kind: "dm", ID: nodeBob}, "", 20)
		require.NoError(t, err)
		var layers []chatpb.DoodleLayer
		for _, m := range page.Messages {
			d, ok, err := chatpb.ParseDoodleMetadata(m.Metadata)
			require.NoError(t, err)
			if ok {
				layers = append(layers, chatpb.DoodleLayer{ID: m.ID, Doodle: d})
			}
		}
		return chatpb.OrderDoodleLayers(layers)
	}
	one, two := read(), read()
	require.Len(t, one, 4)
	require.Equal(t, one, two)
	require.Equal(t, eventAAA, one[0].ID)
}
