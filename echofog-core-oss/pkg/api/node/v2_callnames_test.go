package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/stretchr/testify/require"
)

// The roster of a running call carries the name this side gave the other account.
func TestV2RosterCarriesTheAliasOfTheOtherMember(t *testing.T) {
	r := newV2Room(t)
	a, b := r.peers[0], r.peers[1]
	aSeesB, _ := befriend(t, a, b)
	require.NoError(t, a.api.SetContactProfile(aSeesB, "Сосед", ""))

	secret := call.NewInviteSecret()
	_, err := a.api.JoinCall(secret, "")
	require.NoError(t, err)
	defer func() { _ = a.api.LeaveCall() }()
	_, err = b.api.JoinCall(secret, peerIDOf(t, a).String())
	require.NoError(t, err)
	defer func() { _ = b.api.LeaveCall() }()

	eventually(t, "a names the account of b", func() bool {
		got := a.api.GetCallRoster()
		for _, p := range got.People {
			if p.Peer == peerIDOf(t, b).String() {
				return p.Node == b.wantNode() && p.Name == "Сосед" && len(got.Unknown) == 0
			}
		}
		return false
	})
}
