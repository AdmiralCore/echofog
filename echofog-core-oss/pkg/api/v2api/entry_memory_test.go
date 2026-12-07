package v2api

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/stretchr/testify/require"
)

// Every entry is dead: the keeper goes on to the nodes it remembers, on a phone too.
func TestWithDeadEntriesTheRememberedNodesAreDialed(t *testing.T) {
	for name, phone := range map[string]bool{"desktop": false, "phone": true} {
		t.Run(name, func(t *testing.T) {
			now := time.Unix(1_700_000_000, 0)
			link := &fakeLink{}
			k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })
			if phone {
				k.cfg.entrySession = func() (<-chan struct{}, bool, bool) { return nil, false, true }
			}
			var asked atomic.Int32
			k.cfg.dialRemembered = func(ctx context.Context) int {
				asked.Add(1)
				link.mu.Lock()
				link.join = true // the remembered node answers
				link.mu.Unlock()
				n, _ := link.dial(ctx)
				return n
			}
			k.step(context.Background(), now)
			require.Eventually(t, func() bool { return asked.Load() == 1 && k.Status().State == LinkConnected }, 2*time.Second, 10*time.Millisecond)
		})
	}
}

// The trusted nodes with a session are noted while there is a session at all.
func TestTheKeeperRemembersWhileItIsConnected(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, &fakeLink{join: true}, func() time.Time { return now })
	noted := 0
	k.cfg.remember = func(context.Context) { noted++ }
	k.step(context.Background(), now)
	k.step(context.Background(), now.Add(time.Minute))
	require.NotZero(t, noted)
}

// Only what the user or the build named, and the own mailbox relays, may be remembered: the address a
// contact gives is neither.
func TestOnlyTrustedDevicesMayBeRemembered(t *testing.T) {
	m := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	mask := "0202020202020202020202020202020202020202020202020202020202020202"
	named := "0101010101010101010101010101010101010101010101010101010101010101"
	_, err := m.AddCustom("noise3://192.0.2.11:4430?mask=" + mask + "&device=" + named)
	require.NoError(t, err)
	e := NewEntry(EntryConfig{Boot: m})
	var one, contact [32]byte
	for i := range one {
		one[i], contact[i] = 1, 9
	}
	got := e.trustedDevices([][32]byte{{7}})
	require.Equal(t, "entry", got[one])
	require.Equal(t, "mailbox", got[[32]byte{7}])
	require.NotContains(t, got, contact)
	require.Len(t, got, 2)
}
