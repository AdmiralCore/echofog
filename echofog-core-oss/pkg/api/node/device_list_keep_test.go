package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/stretchr/testify/require"
)

func listAccount(t *testing.T) *identity.Account {
	t.Helper()
	ph, err := identity.NewMnemonic(12)
	require.NoError(t, err)
	a, err := identity.FromMnemonic(ph, "")
	require.NoError(t, err)
	return a
}

func listDevice(t *testing.T) *identity.Device {
	t.Helper()
	d, err := identity.NewDevice()
	require.NoError(t, err)
	return d
}

func listOf(t *testing.T, raw []byte, at time.Time) *objects.DeviceList {
	t.Helper()
	dl, err := objects.VerifyDeviceList(raw, at)
	require.NoError(t, err)
	return dl
}

// keptWith is a record of the kept list under the key ownDeviceList reads.
func keptWith(raw []byte) seqKV { return seqKV{records: map[string][]byte{v2DeviceListRaw: raw}} }

// The device list a profile hands out is the one it kept while that list is the profile's own and has
// time left. In every other case a new one is signed, kept, and numbered above the old one: a kept list
// of another account, of another device, near its end, expired or damaged must never be handed out.
func TestOwnDeviceListIsKeptOnlyWhileItIsOursAndHasTimeLeft(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	acc, dev := listAccount(t), listDevice(t)
	first, err := ownDeviceList(seqKV{records: map[string][]byte{}}, acc, dev, now)
	require.NoError(t, err)
	old := listOf(t, first, now)
	notAfter := time.Unix(int64(old.Env.NotAfter), 0)

	t.Run("the same account and device: kept", func(t *testing.T) {
		got, err := ownDeviceList(keptWith(first), acc, dev, now.Add(time.Hour))
		require.NoError(t, err)
		require.Equal(t, first, got)
	})
	t.Run("another account on the same directory: a new list of the new account", func(t *testing.T) {
		other := listAccount(t)
		kv := keptWith(first)
		got, err := ownDeviceList(kv, other, dev, now)
		require.NoError(t, err)
		require.NotEqual(t, first, got)
		require.Equal(t, [32]byte(other.NodeID()), listOf(t, got, now).NodeID)
		require.Equal(t, got, kv.records[v2DeviceListRaw], "the new list is kept")
	})
	t.Run("another device of the same account: it signs nothing into the account's list", func(t *testing.T) {
		dev2 := listDevice(t)
		kv := keptWith(first)
		got, err := ownDeviceList(kv, acc, dev2, now)
		require.NoError(t, err)
		require.NotEqual(t, first, got)
		require.True(t, listOf(t, got, now).Contains(dev2.Public()), "its card names it")
		require.Nil(t, listOf(t, got, now).By(), "a list of its own settles nothing")
		require.Equal(t, first, kv.records[v2DeviceListRaw], "the account's list stays")
	})
	t.Run("the renewal threshold is ten days before the end", func(t *testing.T) {
		for name, tc := range map[string]struct {
			at   time.Time
			kept bool
		}{
			"eleven days left":           {notAfter.Add(-11 * 24 * time.Hour), true},
			"exactly ten days left":      {notAfter.Add(-10 * 24 * time.Hour), true},
			"a second under ten days":    {notAfter.Add(-10*24*time.Hour + time.Second), false},
			"nine days left":             {notAfter.Add(-9 * 24 * time.Hour), false},
			"a second before the end":    {notAfter.Add(-time.Second), false},
			"after the end (it expired)": {notAfter.Add(time.Hour), false},
		} {
			kv := keptWith(first)
			got, err := ownDeviceList(kv, acc, dev, tc.at)
			require.NoError(t, err, name)
			if tc.kept {
				require.Equal(t, first, got, name)
				continue
			}
			require.NotEqual(t, first, got, name)
			require.Greater(t, listOf(t, got, tc.at).Env.Seq, old.Env.Seq, "%s: the renewed list is numbered above the old one", name)
			require.Equal(t, got, kv.records[v2DeviceListRaw], name)
		}
	})
	t.Run("a damaged kept list is replaced, not an error", func(t *testing.T) {
		kv := keptWith([]byte("junk"))
		got, err := ownDeviceList(kv, acc, dev, now)
		require.NoError(t, err)
		require.NotEqual(t, []byte("junk"), got)
		listOf(t, got, now)
		require.Equal(t, got, kv.records[v2DeviceListRaw])
	})
}
