package v2api

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

func TestV2GroupMetaRightReachesTheScreen(t *testing.T) {
	e := app.ConvEntry{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g"}}
	require.True(t, canOf(e, convlog.Rights{Member: true, Info: true}, true, 0).Info)
	require.False(t, canOf(e, convlog.Rights{Member: true, Manage: true, Roles: true}, true, 0).Info,
		"managing channels and roles does not give the right to rename")
}

// "@all" is offered by the window only where the right is.
func TestCanOfSaysWhoMayNameEverybody(t *testing.T) {
	e := app.ConvEntry{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g"}}
	require.True(t, canOf(e, convlog.Rights{Member: true, MentionAll: true}, true, 0).MentionAll)
	require.False(t, canOf(e, convlog.Rights{Member: true, Manage: true}, true, 0).MentionAll)
}
