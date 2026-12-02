package node

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// Two desktops over their real runtimes: the owner publishes the look of a space; the member reads it and the
// screen of the member is told; the member without the right is refused and nothing changes; the owner takes
// the look away.
func TestV2GroupLookTwoDesktops(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "both are in the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})
	var mu sync.Mutex
	told := 0
	b.api.SubscribeGroupEvents(func(ev GroupEvent) {
		if ev.Kind == "look" && ev.GroupID == g.ID {
			mu.Lock()
			told++
			mu.Unlock()
		}
	})

	l, err := b.api.GroupLook(g.ID)
	require.NoError(t, err)
	require.Empty(t, l.Preset, "a new space has no look")

	const preset = `{"v":1,"name":"Ночь","look":{"theme":"night"}}`
	fid := strings.Repeat("cd", 16)
	require.NoError(t, a.api.SetGroupLook(g.ID, preset, fid))
	require.Eventually(t, func() bool {
		l, err := b.api.GroupLook(g.ID)
		return err == nil && l.Preset == preset && l.Fid == fid && l.By != "" && l.At != 0
	}, 5*time.Second, 50*time.Millisecond, "the member reads the look within 5 s")
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return told > 0 },
		5*time.Second, 50*time.Millisecond, "the screen of the member is told")

	err = b.api.SetGroupLook(g.ID, `{"v":1,"name":"чужое"}`, "")
	require.Error(t, err)
	require.Equal(t, v2Err(app.ErrNoRight).Error(), err.Error(), "the refusal is the one about rights")
	for _, p := range []*v2Peer{a, b} {
		l, err := p.api.GroupLook(g.ID)
		require.NoError(t, err)
		require.Equal(t, preset, l.Preset)
	}

	require.NoError(t, a.api.SetGroupLook(g.ID, "", ""))
	require.Eventually(t, func() bool {
		l, err := b.api.GroupLook(g.ID)
		return err == nil && l.Preset == ""
	}, 5*time.Second, 50*time.Millisecond, "an empty preset takes the look away")
}
