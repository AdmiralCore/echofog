package node

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// MULTIDEVICE-2B-4: a profile made from a link starts as the device the main device listed: its key, its place in the list
// (not the primary one), the account of the main device.
func TestAProfileMadeFromALinkStartsAsTheDeviceTheMainOneListed(t *testing.T) {
	const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"
	mainAcct, err := identity.FromClientMnemonic(phrase, "")
	require.NoError(t, err)
	mainDev, err := identity.NewDevice()
	require.NoError(t, err)
	now := time.Now()
	first, err := mainAcct.SealSingleDeviceList(mainDev, 1, now)
	require.NoError(t, err)
	known, err := objects.VerifyDeviceList(first, now)
	require.NoError(t, err)

	newDev, err := identity.NewDevice()
	require.NoError(t, err)
	list, err := mainAcct.IssueDeviceListFor(known, newDev.Public(), now, false)
	require.NoError(t, err)
	var secrets []byte
	require.NoError(t, newDev.WithSeed(func(b []byte) error { secrets = append(secrets, b...); return nil }))
	require.NoError(t, newDev.Handshake().WithPrivate(func(b []byte) error { secrets = append(secrets, b...); return nil }))
	require.NoError(t, newDev.Masking().WithPrivate(func(b []byte) error { secrets = append(secrets, b...); return nil }))

	p := newV2PeerAs(t, "linked", func(api *NodeApi) (string, error) {
		if err := api.RecoverFromRoot(bip39.NewSeed(phrase, ""), "пароль-linked"); err != nil {
			return "", err
		}
		return "", api.SeedLinked(&app.LinkPackage{Device: secrets, List: list})
	})
	p.start()

	st, err := p.api.GetDeviceState()
	require.NoError(t, err)
	require.False(t, st.Primary, "a linked device does not write")
	require.True(t, st.ReadOnly)
	require.Equal(t, 2, st.Devices)
	require.Equal(t, newDev.ID(), p.api.v2s.device.ID(), "the device is the one of the invitation")
	require.Equal(t, hex.EncodeToString(func() []byte { id := mainAcct.NodeID(); return id[:] }()), p.api.GetMyID())
	// a second seeding of the same profile is refused: the key is not replaced
	require.Error(t, p.api.SeedLinked(&app.LinkPackage{Device: secrets, List: list}))
}
