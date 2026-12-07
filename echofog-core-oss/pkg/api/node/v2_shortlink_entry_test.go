package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/stretchr/testify/require"
)

// The window answers entry-needs-consent with the text it has: a short link names its entry node too.
func TestTheEntryNodeOfAShortLinkCanBeAllowed(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	short := objects.ShortLink{Account: [32]byte{1}, Anchor: [32]byte{2}, Node: "noise3://192.0.2.1:443"}
	notALink := v2api.Err(links.ErrNotLink).Error()
	err := api.AllowLinkEntry(objects.EncodeShortLink(short))
	require.Error(t, err) // there is no running node here
	require.NotEqual(t, notALink, err.Error())
	short.Node = ""
	require.Equal(t, notALink, api.AllowLinkEntry(objects.EncodeShortLink(short)).Error())
}
