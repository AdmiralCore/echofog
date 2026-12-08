package node

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// pixelFake adds the pixel wall to the fake app layer.
type pixelFake struct {
	*fakeMsg
	wall    app.PixelWall
	placed  [][4]int
	setup   []int
	frames  []app.PixelFrame
	fromTo  [2]int
	exports []string
	cleared []string
	err     error
}

func (p *pixelFake) PixelWall(string) (app.PixelWall, error) { return p.wall, p.err }
func (p *pixelFake) PixelPlace(_ context.Context, id string, x, y, c int) error {
	p.placed = append(p.placed, [4]int{x, y, c, len(id)})
	return p.err
}
func (p *pixelFake) PixelSetup(_ context.Context, _ string, enabled bool, w, h, n int) error {
	e := 0
	if enabled {
		e = 1
	}
	p.setup = []int{e, w, h, n}
	return p.err
}
func (p *pixelFake) PixelHistory(_ string, from, limit int) ([]app.PixelFrame, int, error) {
	p.fromTo = [2]int{from, limit}
	return p.frames, len(p.frames) + 5, p.err
}
func (p *pixelFake) PixelClear(_ context.Context, id, node string) error {
	p.cleared = append(p.cleared, id+"/"+node)
	return p.err
}
func (p *pixelFake) PixelExport(_ string, scale int, path string) error {
	p.exports = append(p.exports, path)
	return p.err
}

func newPixelApi(t *testing.T) (*NodeApi, *pixelFake) {
	t.Helper()
	api, f := newMsgApi(t)
	p := &pixelFake{fakeMsg: f}
	api.AttachV2Messenger(p)
	return api, p
}

func TestV2PixelWallMapsTheAppsWall(t *testing.T) {
	api, p := newPixelApi(t)
	p.wall = app.PixelWall{Configured: true, Enabled: true, Width: 8, Height: 8, IntervalSecs: 60, Cells: []byte{1, 255}, Counted: 1,
		NextAt: 99, CanPlace: true, CanSetup: false, Closed: false,
		Pending: []byte{1, 0}, Unconfirmed: 3, MaxUnconfirmed: 16, NeedsModerator: true, CanClear: true}
	got, err := api.PixelWall(groupID)
	require.NoError(t, err)
	require.Equal(t, PixelWallDTO{Configured: true, Enabled: true, Width: 8, Height: 8, IntervalSecs: 60, Cells: []byte{1, 255}, Counted: 1,
		NextAt: 99, CanPlace: true, Pending: []byte{1, 0}, Unconfirmed: 3, MaxUnconfirmed: 16, NeedsModerator: true, CanClear: true}, got)
	require.NoError(t, api.PixelClear(groupID, nodeBob))
	require.Equal(t, []string{groupID + "/" + nodeBob}, p.cleared)
	require.NoError(t, api.PixelPlace(groupID, 3, 4, 5))
	require.Equal(t, [4]int{3, 4, 5, len(groupID)}, p.placed[0])
	require.NoError(t, api.PixelSetup(groupID, true, 128, 128, 300))
	require.Equal(t, []int{1, 128, 128, 300}, p.setup)
	require.NoError(t, api.PixelExport(groupID, 4, "/tmp/w.png"))
	require.Equal(t, []string{"/tmp/w.png"}, p.exports)
}

func TestV2PixelHistoryPagesAndNamesTheAuthorByNode(t *testing.T) {
	api, p := newPixelApi(t)
	p.frames = []app.PixelFrame{{X: 1, Y: 2, Color: 3, Author: nodeBob, TS: 7, Confirmed: true}}
	got, err := api.PixelHistory(groupID, 10, 50)
	require.NoError(t, err)
	require.Equal(t, [2]int{10, 50}, p.fromTo)
	require.Equal(t, 6, got.Total)
	require.Equal(t, []PixelFrameDTO{{X: 1, Y: 2, Color: 3, Author: nodeBob, TS: 7, Confirmed: true}}, got.Frames)
	p.frames = nil
	got, _ = api.PixelHistory(groupID, 0, 10)
	require.NotNil(t, got.Frames, "no frames is [], not null")
}

func TestV2PixelErrorsAreTheUsersTexts(t *testing.T) {
	api, p := newPixelApi(t)
	p.err = app.ErrPixelWait
	require.Equal(t, app.UserMessage(app.ErrPixelWait), api.PixelPlace(groupID, 1, 1, 1).Error())
	for _, e := range []error{app.ErrPixelUnconfirmed, app.ErrPixelNeedsModerator} {
		p.err = e
		require.Equal(t, app.UserMessage(e), api.PixelPlace(groupID, 1, 1, 1).Error())
		require.NotEqual(t, e.Error(), app.UserMessage(e), "a text for the user, not the code's")
	}
	p.err = app.ErrNoRight
	_, err := api.PixelWall(groupID)
	require.Equal(t, app.UserMessage(app.ErrNoRight), err.Error())
}

func TestV2PixelWallSaysNotBuiltBeforeTheAppIsAttached(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	_, err := api.PixelWall(groupID)
	require.ErrorIs(t, err, ErrV2NotBuilt)
}

func TestV2PixelEventsReachTheFrontend(t *testing.T) {
	api, f := newMsgApi(t)
	f.groups = []app.GroupInfo{{ID: groupID, Title: "Команда"}}
	var got []GroupEvent
	api.SubscribeGroupEvents(func(e GroupEvent) { got = append(got, e) })
	f.pushGroup(app.GroupEvent{Kind: "pixel", Group: groupID})
	require.Len(t, got, 1)
	require.Equal(t, GroupEvent{Kind: "pixel", GroupID: groupID, Title: "Команда"}, got[0])
}
