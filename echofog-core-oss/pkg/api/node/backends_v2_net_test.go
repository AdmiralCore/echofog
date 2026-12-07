package node

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

// stubV2App implements the methods the tests use; the embedded interface satisfies the rest.
type stubV2App struct {
	v2App
	mode       app.Mode
	joinErr    error
	previewErr error
	contacts   []app.Contact
	blocked    []app.BlockedEntry
	invited    app.InviteRequest
	revoked    []string
}

func (s *stubV2App) SetMode(m app.Mode) error { s.mode = m; return nil }
func (s *stubV2App) AccessStatus(context.Context) (app.AccessStatus, error) {
	return app.AccessStatus{Mode: app.ModePublic, NextMode: app.ModeHidden, Link: "echofog://join?v=2&card=X", WebLink: "https://h/join/#join?v=2&card=X",
		Joined: []app.Joined{{Pass: "aabb", JoinedAt: time.Unix(5, 0), Connected: true}}}, nil
}
func (s *stubV2App) Preview(string) (app.LinkInfo, error) {
	if s.previewErr != nil {
		return app.LinkInfo{}, s.previewErr
	}
	return app.LinkInfo{Kind: "invitation", Node: "n1"}, nil
}
func (s *stubV2App) AddByLink(context.Context, string) (app.Contact, error) {
	if s.joinErr != nil {
		return app.Contact{}, s.joinErr
	}
	return app.Contact{Node: "n1"}, nil
}
func (s *stubV2App) Contacts() ([]app.Contact, error)         { return s.contacts, nil }
func (s *stubV2App) BlockedList() ([]app.BlockedEntry, error) { return s.blocked, nil }
func (s *stubV2App) Invite(_ context.Context, r app.InviteRequest) (app.Invitation, error) {
	s.invited = r
	return app.Invitation{Pass: "0102", Link: "echofog://join?v=2&card=Y&s=Z", Entries: r.Entries, Expires: time.Unix(100, 0)}, nil
}
func (s *stubV2App) Passes(context.Context) ([]app.PassView, error) {
	return []app.PassView{{ID: "0102", Kind: "invitation", State: "used", Created: time.Unix(1, 0), LinkExpires: time.Unix(9, 0), MaxEntries: 2}}, nil
}
func (s *stubV2App) RevokePass(_ context.Context, id string) (app.PassView, error) {
	s.revoked = append(s.revoked, id)
	return app.PassView{ID: id, State: "revoked"}, nil
}
func (s *stubV2App) NetStatus() app.NetStatus {
	return app.NetStatus{Running: true, NetClass: "censored", Sessions: 2, Relay: 1, Direct: 1,
		Peers: []app.PeerStatus{{Device: "aabbccdd", Path: "direct"}, {Device: "11223344", Path: "relay"}}}
}
func (s *stubV2App) Report() string                    { return "EchoFog connection report — stub" }
func (s *stubV2App) Subscribe(func(app.Notice)) func() { return func() {} }
func (s *stubV2App) LastUpdate() *app.UpdateView       { return nil }

func TestAttachV2SwitchesTheNetworkAndContactsDomains(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	require.IsType(t, v2PendingBackend{}, api.backends.net)
	api.AttachV2(&stubV2App{})
	require.IsType(t, &v2DesktopNet{}, api.backends.net)
	require.IsType(t, &v2ContactBackend{}, api.backends.contact)
	require.IsType(t, v2PendingBackend{}, api.backends.chat, "other domains stay pending")

	v1 := newFacadeNode(t, config.ProtocolV1)
	v1.AttachV2(&stubV2App{})
	require.IsType(t, &v1NetBackend{}, v1.backends.net, "protocol 1 ignores the v2 app")
}

func TestV2NetworkBackendDelegatesToTheApp(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	st := &stubV2App{}
	api.AttachV2(st)

	acc, err := api.GetAccessStatus()
	require.NoError(t, err)
	require.Equal(t, "public", acc.Mode)
	require.Equal(t, "hidden", acc.NextMode)
	require.Equal(t, "echofog://join?v=2&card=X", acc.Link)
	require.Equal(t, []JoinedPeer{{PeerID: "aabb", JoinedAt: 5, Connected: true}}, acc.Joined)

	require.NoError(t, api.SetAccessMode("hidden"))
	require.Equal(t, app.ModeHidden, st.mode)
	st.mode = ""
	err = api.SetAccessMode("isolated")
	require.Error(t, err)
	require.Empty(t, st.mode, "an unsupported mode must not reach the app")
	require.NotErrorIs(t, err, ErrV2NotBuilt)

	info, err := api.ParseInvite("x")
	require.NoError(t, err)
	require.Equal(t, InviteInfo{PeerID: "n1", Private: true, Protocol: 2}, info)
	id, err := api.JoinInvite("x")
	require.NoError(t, err)
	require.Equal(t, "n1", id)

	require.ErrorIs(t, api.ConnectToPeer("1.2.3.4:5/ab"), ErrV2NotBuilt, "an address connect has no v2 meaning yet")
}

func TestV2ErrorsReachTheUIAsRussianTextWithoutInternals(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&stubV2App{joinErr: errors.New("dial 203.0.113.9:443: refused")})
	_, err := api.JoinInvite("x")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "203.0.113")
	require.Regexp(t, `[а-я]`, err.Error())
}

func TestV2LinkErrorsAreToldApart(t *testing.T) {
	// An expired link, one of another version, a damaged one, a revoked one and text that is no
	// link at all must read as five different things, never as one "not a link" refusal.
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"expired", links.ErrExpired, "срок"},
		{"other version", links.ErrOtherVersion, "версией"},
		{"damaged", links.ErrMismatch, "повреждена"},
		{"revoked", links.ErrRevoked, "отозвана"},
		{"not a link", links.ErrNotLink, "не ссылка EchoFog"},
	}
	seen := map[string]string{}
	for _, tc := range cases {
		api := newFacadeNode(t, config.ProtocolV2)
		api.AttachV2(&stubV2App{previewErr: tc.err, joinErr: tc.err})
		_, err := api.ParseInvite("x")
		require.Error(t, err)
		require.Contains(t, err.Error(), tc.want, tc.name)
		seen[err.Error()] = tc.name
	}
	require.Len(t, seen, len(cases), "the refusals must not read the same: %v", seen)
}

func TestV2PassesShowTheLinkOnlyAtCreation(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	st := &stubV2App{}
	api.AttachV2(st)
	p, err := api.CreatePass(PassRequest{Label: "Аня", Days: 7, Devices: 3})
	require.NoError(t, err)
	require.Equal(t, app.InviteRequest{Days: 7, Entries: 3}, st.invited)
	require.Equal(t, "echofog://join?v=2&card=Y&s=Z", p.Link)
	list, err := api.ListPasses()
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Empty(t, list[0].Link, "a listed pass must not carry the invitation secret")
	require.Equal(t, "used_up", list[0].State)
	require.NoError(t, api.RemoveJoinedPeer("aabb"))
	require.Equal(t, []string{"aabb"}, st.revoked)
}

func TestV2ContactsAndBlocklist(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&stubV2App{contacts: []app.Contact{{Node: "a", Alias: "Аня"}, {Node: "b", Alias: "Борис", Blocked: true, Added: time.Unix(7, 0)}},
		blocked: []app.BlockedEntry{{Node: "c", At: time.Unix(20, 0)}, {Node: "b", Alias: "Борис"}}})
	got, err := api.GetContacts()
	require.NoError(t, err)
	require.Equal(t, []dto.ContactDTO{{PeerID: "a", PubKey: "a", Alias: "Аня"}}, got)
	bl, err := api.GetBlockedPeers()
	require.NoError(t, err)
	require.Equal(t, []BlockedDTO{{PeerID: "c", At: 20}, {PeerID: "b", Alias: "Борис"}}, bl)
}

func TestV2NetworkStatusHasNoAddresses(t *testing.T) {
	api := newFacadeNode(t, config.ProtocolV2)
	api.AttachV2(&stubV2App{})
	peers := api.GetPeers()
	require.Len(t, peers, 2)
	for _, p := range peers {
		require.Empty(t, p.Address)
		require.EqualValues(t, 2, p.ProtocolVersion)
	}
	require.Equal(t, NetworkStats{Online: true, ConnectedPeers: 2, State: "connected", Sessions: 2}, api.GetNetworkStats())
	g, err := api.GetGuardStatus()
	require.NoError(t, err)
	require.Equal(t, "censored", g.Mode)
	rep, err := api.ConnectionReport("0.3.0")
	require.NoError(t, err)
	// the title of the report of the app is replaced by that of the form
	require.True(t, strings.HasPrefix(rep.Text, v2api.PublicReportTitle), rep.Text)
	require.True(t, strings.HasPrefix(rep.Full, v2api.FullReportTitle), rep.Full)
	require.Equal(t, "0.3.0", rep.Version)
}
