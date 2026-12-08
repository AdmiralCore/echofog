package node

import (
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/network/access"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// The link the sharing card copies is the one GetExitLink answers: the whole link on one line, with
// the https form messengers make tappable. The copy button must never re-word, wrap or trim it.
func TestV2ExitLinkIsTheWholeLinkOnOneLine(t *testing.T) {
	api, f := newExitApi(t, true)
	require.NoError(t, api.StartSharing(SharingConfig{}))
	f.mu.Lock()
	f.link = "echofog://join?v=2&card=EXITLINK"
	f.linkWeb = ""
	f.mu.Unlock()

	got, err := api.GetExitLink()
	require.NoError(t, err)
	require.Equal(t, "echofog://join?v=2&card=EXITLINK", got.Link)
	require.False(t, strings.ContainsAny(got.Link, " \t\r\n"), "the link carries white space: %q", got.Link)
	require.Equal(t, access.WebLink(got.Link), got.Web, "the https form comes from access.WebLink")
	require.True(t, strings.HasPrefix(got.Web, "https://"), got.Web)
}

// The sharing card and the copy button must show the same string: the card draws Access.Web and the
// copy asks GetExitLink, so a core without a page host still has to fill the https fallback in both.
func TestV2SharingStatusShowsExactlyTheCopiedLink(t *testing.T) {
	api, f := newExitApi(t, true)
	require.NoError(t, api.StartSharing(SharingConfig{}))
	f.mu.Lock()
	f.linkWeb = ""
	f.mu.Unlock()

	got, err := api.GetExitLink()
	require.NoError(t, err)
	st := api.GetSharingStatus()
	require.NotNil(t, st.Access)
	require.NotEmpty(t, got.Web, "the card has no https form")
	require.Equal(t, got.Link, st.Access.Link)
	require.Equal(t, got.Web, st.Access.Web, "the card shows a link other than the copied one")
}

// Revoking the link closes the open access and reissues the card, so the link people already have is
// not the one handed out any more. The sharing itself stays on.
func TestV2SharingNewLinkRevokesTheWindowAndReissues(t *testing.T) {
	api, f := newExitApi(t, true)
	require.NoError(t, api.StartSharing(SharingConfig{}))
	old, err := api.GetExitLink()
	require.NoError(t, err)

	got, err := api.SharingNewLink()
	require.NoError(t, err)
	require.NotEqual(t, old.Link, got.Link, "the link did not change")
	require.False(t, strings.ContainsAny(got.Link, " \t\r\n"), "the new link carries white space: %q", got.Link)
	require.Equal(t, []string{"enable", "revoke-any", "disable", "enable"}, f.log)
	require.True(t, api.GetSharingStatus().Enabled, "sharing was turned off by the revoke")
}

// A sharing that is off has no link: the screen disables its buttons, and the core refuses too.
func TestV2ExitLinkWhenSharingIsOff(t *testing.T) {
	api, f := newExitApi(t, true)
	f.mu.Lock()
	f.err = app.ErrExitNotOn
	f.mu.Unlock()
	_, err := api.GetExitLink()
	require.Error(t, err)
	require.Equal(t, app.UserMessage(app.ErrExitNotOn), err.Error())
	require.False(t, strings.Contains(err.Error(), "app:"), err.Error())
}

// Without an exit host the call is not built, as every other exit call on such an app.
func TestV2ExitLinkWithoutAHost(t *testing.T) {
	api, f := newExitApi(t, false)
	_, err := api.GetExitLink()
	require.ErrorIs(t, err, ErrV2NotBuilt)
	require.Empty(t, f.log)
}
