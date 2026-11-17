package node

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/stretchr/testify/require"
)

// phoneFakeMsg adds the game to the fake app layer.
type phoneFakeMsg struct {
	*fakeMsg
	view app.PhoneView
	err  error
	got  struct {
		ref  app.ChatRef
		game string
	}
}

func (p *phoneFakeMsg) PhoneGame(_ context.Context, ref app.ChatRef, game string) (app.PhoneView, error) {
	p.got.ref, p.got.game = ref, game
	return p.view, p.err
}

func TestV2PhoneGameIsTheReceiversStateAsItIs(t *testing.T) {
	api := newFacadeNode(t, 2)
	f := &phoneFakeMsg{fakeMsg: &fakeMsg{}}
	f.view = app.PhoneView{PhoneState: chatpb.PhoneState{GameID: eventAAA, Over: true, Players: []string{nodeMe, nodeBob}}, Self: nodeMe, NowMS: 7}
	api.AttachV2Messenger(f)
	got, err := api.PhoneGame(ChatRef{Kind: "group", ID: groupID, Channel: "news"}, eventAAA)
	require.NoError(t, err)
	require.Equal(t, f.view, got)
	require.Equal(t, app.ChatRef{Kind: "group", ID: groupID, Channel: "news"}, f.got.ref)
	require.Equal(t, eventAAA, f.got.game)
}

func TestV2PhoneGameErrorsReachTheUserAsRussianText(t *testing.T) {
	api := newFacadeNode(t, 2)
	f := &phoneFakeMsg{fakeMsg: &fakeMsg{}, err: app.ErrNotAGame}
	api.AttachV2Messenger(f)
	_, err := api.PhoneGame(ChatRef{Kind: "group", ID: groupID}, eventAAA)
	require.Error(t, err)
	require.Equal(t, "Это не игра, или игра в этом чате не засчитана", err.Error())
}

func TestV2PhoneGameAnAppWithoutGamesIsNotBuilt(t *testing.T) {
	api, _ := newMsgApi(t) // the plain fake does not know games
	_, err := api.PhoneGame(ChatRef{Kind: "group", ID: groupID}, eventAAA)
	require.ErrorIs(t, err, ErrV2NotBuilt)
}
