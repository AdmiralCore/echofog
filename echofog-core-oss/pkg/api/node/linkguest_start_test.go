package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// 1190b: the guest of a computer has the country of the person before its node starts, and none starts without one.
func TestTheGuestOfAComputerStartsWithTheCountryAndNotWithoutIt(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA"} {
		t.Setenv(v, home)
	}
	stop := errors.New("looked at, not started")
	var atStart []string
	var dir string
	was := startGuestNode
	t.Cleanup(func() { startGuestNode = was })
	startGuestNode = func(api *NodeApi) error {
		st, err := api.GetCountry()
		require.NoError(t, err)
		atStart = append(atStart, st.Code)
		dir = filepath.Dir(api.node.Cfg.Storage.DatabasePath)
		require.Contains(t, dir, home, "the test must stay in its own root")
		return stop
	}

	for _, no := range []string{"", "usa", "none"} {
		_, _, err := StartLinkGuest(context.Background(), no)
		require.Error(t, err, no)
	}
	require.Empty(t, atStart, "no guest starts without a country")

	_, _, err := StartLinkGuest(context.Background(), "ua")
	require.ErrorIs(t, err, stop)
	require.Equal(t, []string{"UA"}, atStart)
	_, err = os.Stat(dir)
	require.True(t, os.IsNotExist(err), "the profile of a guest that did not start is deleted")
}
