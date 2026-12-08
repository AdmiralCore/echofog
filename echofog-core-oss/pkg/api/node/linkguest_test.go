package node

import (
	"encoding/hex"
	"errors"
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
	// as the main device hands it over: the lanes are numbered
	both, err := objects.VerifyDeviceList(list, now)
	require.NoError(t, err)
	list, err = mainAcct.NumberDeviceList(both, mainDev.Public(), 0, now)
	require.NoError(t, err)
	var secrets []byte
	require.NoError(t, newDev.WithSeed(func(b []byte) error { secrets = append(secrets, b...); return nil }))
	require.NoError(t, newDev.Handshake().WithPrivate(func(b []byte) error { secrets = append(secrets, b...); return nil }))
	require.NoError(t, newDev.Masking().WithPrivate(func(b []byte) error { secrets = append(secrets, b...); return nil }))

	p := newV2PeerAs(t, "linked", func(api *NodeApi) (string, error) {
		if err := api.RecoverFromRoot(bip39.NewSeed(phrase, ""), "пароль-linked"); err != nil {
			return "", err
		}
		if err := api.SeedLinked(&app.LinkPackage{Device: secrets, List: list}); err != nil {
			return "", err
		}
		// a second seeding before the first start is refused for the key that is there (not for a lock of a running store)
		other, err := identity.NewDevice()
		if err != nil {
			return "", err
		}
		var again []byte
		if err := other.WithSeed(func(b []byte) error { again = append(again, b...); return nil }); err != nil {
			return "", err
		}
		_ = other.Handshake().WithPrivate(func(b []byte) error { again = append(again, b...); return nil })
		_ = other.Masking().WithPrivate(func(b []byte) error { again = append(again, b...); return nil })
		if err := api.SeedLinked(&app.LinkPackage{Device: again, List: list}); err == nil {
			return "", errors.New("a second seeding replaced the device key")
		}
		return "", nil
	})
	p.start()

	st, err := p.api.GetDeviceState()
	require.NoError(t, err)
	require.False(t, st.Primary)
	require.False(t, st.ReadOnly, "a linked device writes, in its own lane")
	require.Equal(t, 2, st.Devices)
	require.Equal(t, newDev.ID(), p.api.v2s.device.ID(), "the device is the one of the invitation")
	require.Equal(t, hex.EncodeToString(func() []byte { id := mainAcct.NodeID(); return id[:] }()), p.api.GetMyID())
	// a second seeding of the same profile is refused: the key is not replaced
	require.Error(t, p.api.SeedLinked(&app.LinkPackage{Device: secrets, List: list}))
}
