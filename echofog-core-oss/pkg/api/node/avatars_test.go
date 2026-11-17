package node

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// avatarFake adds the pose sets to the fake app layer.
type avatarFake struct {
	*fakeMsg
	sets []app.AvatarEntry
	set  [][2]any
	err  error
}

func (a *avatarFake) GroupAvatars(string) ([]app.AvatarEntry, error) { return a.sets, a.err }
func (a *avatarFake) GroupAvatarPose(_ context.Context, _ string, slot int, img []byte) error {
	a.set = append(a.set, [2]any{slot, len(img)})
	return a.err
}

func TestV2GroupAvatarsMapsTheSetsToBase64(t *testing.T) {
	api, f := newMsgApi(t)
	a := &avatarFake{fakeMsg: f}
	api.AttachV2Messenger(a)
	e := app.AvatarEntry{Node: nodeBob}
	e.Poses[0], e.Poses[1] = []byte("rest"), []byte("open")
	a.sets = []app.AvatarEntry{e}
	got, err := api.GroupAvatars(groupID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, nodeBob, got[0].Node)
	require.Len(t, got[0].Poses, 6)
	require.Equal(t, base64.StdEncoding.EncodeToString([]byte("rest")), got[0].Poses[0])
	require.Equal(t, "", got[0].Poses[5])
}

func TestV2GroupAvatarPoseDecodesAndRefusesJunk(t *testing.T) {
	api, f := newMsgApi(t)
	a := &avatarFake{fakeMsg: f}
	api.AttachV2Messenger(a)
	require.NoError(t, api.GroupAvatarPose(groupID, 1, base64.StdEncoding.EncodeToString([]byte("abc"))))
	require.NoError(t, api.GroupAvatarPose(groupID, 1, ""))
	require.Equal(t, [][2]any{{1, 3}, {1, 0}}, a.set)
	require.Error(t, api.GroupAvatarPose(groupID, 0, "***not base64***"))
	// a 10 MB picture is refused before it is decoded or passed on
	require.Error(t, api.GroupAvatarPose(groupID, 0, strings.Repeat("A", 14<<20)))
	require.Len(t, a.set, 2)
}
