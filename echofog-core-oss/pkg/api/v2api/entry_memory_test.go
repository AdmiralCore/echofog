package v2api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/entrymem"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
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

// The entry nodes do not even refuse: the remembered ones are dialed without waiting for them, so that
// the way in takes seconds and not the whole term of the dial.
func TestSilentEntriesDoNotHoldTheRememberedNodesBack(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	link := &fakeLink{}
	k := newKeeperForTest(&fakeProbe{fp: "wifi", up: true}, link, func() time.Time { return now })
	k.cfg.timeout = 6 * time.Second
	var gaveUp atomic.Bool
	k.cfg.dialEntries = func(ctx context.Context) (int, string) {
		<-ctx.Done()
		gaveUp.Store(true)
		return 0, "timeout"
	}
	var early atomic.Bool
	started := time.Now()
	var took time.Duration
	k.cfg.dialRemembered = func(context.Context) int {
		early.Store(!gaveUp.Load())
		took = time.Since(started)
		link.mu.Lock()
		link.sessions++
		link.mu.Unlock()
		return 1
	}
	k.step(context.Background(), now)
	require.True(t, early.Load(), "asked only after the entries gave up")
	require.Less(t, took, 10*time.Second)
	require.Equal(t, LinkConnected, k.Status().State)
}

// What the screen shows of the memory, and what "forget" takes away.
func TestTheScreenListsTheRememberedNodesAndForgetsThem(t *testing.T) {
	disk := memoryKV{}
	var one, two [32]byte
	one[0], two[0] = 1, 2
	raw, err := json.Marshal([]map[string]any{
		{"d": one[:], "r": "relay", "l": []string{"x"}, "ok": time.Now().Unix()},
		{"d": two[:], "r": "mailbox", "l": []string{"y"}, "ok": time.Now().Unix() - 60},
	})
	require.NoError(t, err)
	require.NoError(t, disk.Put([]byte("nodes"), raw))
	e := &Entry{mem: entrymem.Open(disk, time.Now)}

	var st BootstrapStatus
	e.FillMemory(&st)
	require.Len(t, st.Remembered, 2)
	require.Equal(t, hex.EncodeToString(one[:]), st.Remembered[0].ID)
	require.Equal(t, "relay", st.Remembered[0].Role)
	require.NotZero(t, st.Remembered[0].LastOK)

	require.NoError(t, e.ForgetRemembered(st.Remembered[0].ID))
	require.Len(t, e.Remembered(), 1)
	require.Error(t, e.ForgetRemembered("not a node"))
	require.NoError(t, e.ForgetRemembered("")) // all of them
	require.Empty(t, e.Remembered())
}

type memoryKV map[string][]byte

func (m memoryKV) Get(k []byte) ([]byte, error) {
	if v, ok := m[string(k)]; ok {
		return v, nil
	}
	return nil, errors.New("no record")
}

func (m memoryKV) Put(k, v []byte) error { m[string(k)] = append([]byte(nil), v...); return nil }

// keptNode is a memory with one node in it.
func keptNode(t *testing.T) (*entrymem.Memory, [32]byte) {
	t.Helper()
	var one [32]byte
	one[0] = 1
	raw, err := json.Marshal([]map[string]any{{"d": one[:], "r": "relay", "l": []string{"x"}, "ok": time.Now().Unix()}})
	require.NoError(t, err)
	disk := memoryKV{}
	require.NoError(t, disk.Put([]byte("nodes"), raw))
	return entrymem.Open(disk, time.Now), one
}

// In anonymous mode there is no memory, not even one handed in: nothing is noted, listed or dialed.
func TestAnAnonymousNodeHasNoMemory(t *testing.T) {
	m, _ := keptNode(t)
	boot := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now, Anonymous: true})
	e := NewEntry(EntryConfig{Runtime: &v2node.Runtime{}, Boot: boot, Memory: m})
	require.Nil(t, e.Memory())
	require.Empty(t, e.Remembered())
	require.Zero(t, e.DialRemembered(context.Background()))
	e.Remember(context.Background())
}

// The services of one stack share the memory: what one forgets, the other does not hold either.
func TestWhatOneServiceForgetsTheOtherDoesNotKeep(t *testing.T) {
	m, one := keptNode(t)
	boot := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	cfg := EntryConfig{Runtime: &v2node.Runtime{}, Boot: boot, Memory: m}
	screen, keeper := NewEntry(cfg), NewEntry(cfg)
	require.Len(t, keeper.Remembered(), 1)
	require.NoError(t, screen.ForgetRemembered(hex.EncodeToString(one[:])))
	require.Empty(t, keeper.Remembered())
}

// A node that came with a link is not remembered: nobody has agreed to keep it.
func TestANodeFromALinkIsNotTrusted(t *testing.T) {
	m := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	_, added, err := m.AddFromLink("noise3://203.0.113.7:443?mask=" + strings.Repeat("02", 32) + "&device=" + strings.Repeat("01", 32))
	require.NoError(t, err)
	require.True(t, added)
	require.Empty(t, NewEntry(EntryConfig{Boot: m}).trustedDevices(nil))
}

// One remembered line that does not read leaves the others to be dialed.
func TestABadRememberedLineDoesNotStopTheOthers(t *testing.T) {
	good := "noise3://192.0.2.11:4430?mask=" + strings.Repeat("02", 32) + "&device=" + strings.Repeat("01", 32)
	es := rememberedEntries([]entrymem.Line{{Text: "garbage"}, {Text: good}}, time.Now())
	require.Len(t, es, 1)
	require.True(t, es[0].Remembered, "no exemption of the user's own entries")
	require.False(t, es[0].FromLink, "a remembered node asks for no consent")
}

// With the consent of the user the node of a link is one to keep, as the order of the memory says.
func TestANodeFromALinkIsTrustedAfterConsent(t *testing.T) {
	m := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	line := "noise3://203.0.113.7:443?mask=" + strings.Repeat("02", 32) + "&device=" + strings.Repeat("01", 32)
	_, _, err := m.AddFromLink(line)
	require.NoError(t, err)
	e := NewEntry(EntryConfig{Boot: m})
	require.Len(t, e.linkedOnly(), 1)
	_, err = m.Consent(line)
	require.NoError(t, err)
	require.Len(t, e.trustedDevices(nil), 1)
	require.Empty(t, e.linkedOnly())
}
