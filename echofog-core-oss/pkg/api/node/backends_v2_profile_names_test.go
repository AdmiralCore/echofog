package node

import (
	"encoding/base64"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

var facadeJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3}

// The name and the picture of the account reach the app layer, and the setting of the contact permit too.
func TestNodeApiProfileReachesTheApp(t *testing.T) {
	api, f := newMsgApi(t)
	require.NoError(t, api.SetOwnProfile("Аня", base64.StdEncoding.EncodeToString(facadeJPEG)))
	require.True(t, f.called("SetOwnProfile:Аня:ffd8ffe0010203"))
	require.NoError(t, api.SetOwnProfile("Аня", ""))
	require.True(t, f.called("SetOwnProfile:Аня:"))
	require.Error(t, api.SetOwnProfile("Аня", "это не base64"), "a picture that cannot be read is refused")

	on, err := api.AllowContactFromSpaces()
	require.NoError(t, err)
	require.False(t, on, "off by default")
	require.NoError(t, api.SetAllowContactFromSpaces(true))
	on, err = api.AllowContactFromSpaces()
	require.NoError(t, err)
	require.True(t, on)
}

// A request to join and a message request carry the name and the picture the other side published.
func TestNodeApiRequestsCarryNameAndPicture(t *testing.T) {
	api, f := newMsgApi(t)
	f.joins = []app.JoinRequest{{Node: nodeBob, TS: 7, Name: "Боб", Avatar: facadeJPEG}}
	reqs, err := api.GroupJoinRequests(groupID)
	require.NoError(t, err)
	require.Len(t, reqs, 1)
	require.Equal(t, "Боб", reqs[0].Name)
	require.Equal(t, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(facadeJPEG), reqs[0].Avatar)

	f.entries = []app.ConvEntry{{Ref: app.ChatRef{Kind: "dm", ID: nodeBob}, Kind: "direct", PeerID: nodeBob, Request: true, Name: "Боб", Avatar: facadeJPEG}}
	rows, err := api.Conversations()
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "Боб", rows[0].Name)
	require.Equal(t, base64.StdEncoding.EncodeToString(facadeJPEG), rows[0].Avatar)
}
