package node

import (
	"strconv"
	"testing"
	"time"

	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/stretchr/testify/require"
)

// seqKV is the one record nextDeviceListSeq keeps.
type seqKV struct {
	store.KV
	records map[string][]byte
}

func (k seqKV) Get(key []byte) ([]byte, error) {
	if v, ok := k.records[string(key)]; ok {
		return v, nil
	}
	return nil, store.ErrNotFound
}

func (k seqKV) Put(key, value []byte) error {
	k.records[string(key)] = append([]byte(nil), value...)
	return nil
}

// The number of a device list is at least the time of issue in seconds and always above the last
// one of this profile: a profile restored on an empty directory is above the lost one.
func TestDeviceListSeqFollowsTheClockAndNeverGoesBack(t *testing.T) {
	const now = 1_700_000_000
	for name, tc := range map[string]struct {
		stored string
		now    int64
		want   uint64
	}{
		"a new or restored profile":         {"", now, now},
		"a profile that counted from one":   {"41", now, now},
		"a second start in the same second": {strconv.Itoa(now), now, now + 1},
		"the clock went back":               {strconv.Itoa(now + 500), now, now + 501},
		"a later start":                     {strconv.Itoa(now), now + 60, now + 60},
	} {
		kv := seqKV{records: map[string][]byte{}}
		if tc.stored != "" {
			kv.records[v2DeviceListSeq] = []byte(tc.stored)
		}
		got, err := v2api.NextDeviceListSeq(kv, v2DeviceListSeq, time.Unix(tc.now, 0))
		require.NoError(t, err, name)
		require.Equal(t, tc.want, got, name)
		require.Equal(t, strconv.FormatUint(tc.want, 10), string(kv.records[v2DeviceListSeq]), name+": kept")
	}
}

func contactDeviceList(t *testing.T, holder *v2Peer, of [32]byte) *objects.DeviceList {
	t.Helper()
	holder.api.v2l.Lock()
	s := holder.api.v2s
	holder.api.v2l.Unlock()
	require.NotNil(t, s)
	return s.rt.Cards().Devices(v2node.NodeID(of))
}

func deviceOf(t *testing.T, p *v2Peer) *v2Stack {
	t.Helper()
	p.api.v2l.Lock()
	defer p.api.v2l.Unlock()
	require.NotNil(t, p.api.v2s)
	return p.api.v2s
}

// receives says whether the chat of p with from shows the text.
func receives(t *testing.T, p *v2Peer, from, text string) {
	t.Helper()
	eventually(t, "the message arrives: "+text, func() bool {
		page, err := p.api.ChatHistory(ChatRef{Kind: "dm", ID: from}, "", 50)
		if err != nil {
			return false
		}
		for _, m := range page.Messages {
			if m.Text == text {
				return true
			}
		}
		return false
	})
}

func say(t *testing.T, p *v2Peer, to, text string) {
	t.Helper()
	_, err := p.api.ChatSend(ChatRef{Kind: "dm", ID: to}, SendRequest{Text: text})
	require.NoError(t, err)
}

// takeOverAccount is what the person does on a profile restored from the phrase when the primary device is lost, and
// the restart after which the cards carry the new list.
func takeOverAccount(t *testing.T, p *v2Peer) {
	t.Helper()
	require.False(t, deviceOf(t, p).rt.DeviceRole().Writer, "a profile restored from the phrase signs no list of its own")
	require.NoError(t, deviceOf(t, p).rt.ResetDevices())
	require.NoError(t, p.api.restartV2())
}

// A has run several times and B holds its device list. A is lost and restored from the phrase into
// an empty directory and takes the account over: B takes the list of the new device, and messages go both ways.
func TestV2ContactTakesTheDeviceListOfARestoredAccount(t *testing.T) {
	a, b := newV2Peer(t, "a"), newV2Peer(t, "b")
	a.other, b.other = b, a
	// Clients without a listener publish nothing. With no stand-in directory the runtime learns a
	// contact's list and prekeys from the sessions alone, as it does for such a client.
	a.api.v2h.ChatDir, b.api.v2h.ChatDir = nil, nil
	a.start()
	b.start()
	for range 3 {
		require.NoError(t, a.api.restartV2())
	}
	aSeesB, bSeesA := befriend(t, a, b)
	say(t, a, aSeesB, "до восстановления")
	receives(t, b, bSeesA, "до восстановления")

	account := deviceOf(t, a).account.NodeID()
	lost := contactDeviceList(t, b, account)
	require.NotNil(t, lost, "b holds the list of a")
	a.api.StopNode()
	// A list is numbered by the clock and above the last one of its profile. The three restarts of
	// a above came inside one second, so its number is up to three seconds ahead of the clock, and a
	// profile restored before the clock has passed it numbers its list below the lost one: b keeps
	// the lost one, as a reader keeps the highest. A real restore comes long after the restarts.
	for time.Now().Unix() <= int64(lost.Env.Seq) {
		time.Sleep(50 * time.Millisecond)
	}

	restored := restoredV2Peer(t, "a", a.mnemonic)
	restored.other, b.other = b, restored
	restored.api.v2h.ChatDir = nil
	restored.start()
	require.Equal(t, account, deviceOf(t, restored).account.NodeID(), "the same account")
	takeOverAccount(t, restored)

	againSeesB, bSeesAgain := befriend(t, restored, b)
	require.Equal(t, bSeesA, bSeesAgain)

	device := deviceOf(t, restored).device.Public()
	eventually(t, "b takes the new device list", func() bool {
		dl := contactDeviceList(t, b, account)
		return dl != nil && dl.Env.Seq > lost.Env.Seq && dl.Contains(device)
	})
	say(t, restored, againSeesB, "после восстановления")
	receives(t, b, bSeesAgain, "после восстановления")
	say(t, b, bSeesAgain, "и обратно")
	receives(t, restored, againSeesB, "и обратно")
}

// ownDeviceListSeq is the number of the device list in the peer card the running node hands out.
func ownDeviceListSeq(t *testing.T, p *v2Peer) uint64 {
	t.Helper()
	raw, ok := deviceOf(t, p).rt.Cards().Own(objects.ScopePeer)
	require.True(t, ok, "the node has a peer card")
	card, err := objects.VerifyCard(raw, time.Now())
	require.NoError(t, err)
	return card.Devices.Env.Seq
}

// A restart of the runtime keeps the device list it signed while that list is valid: the number does
// not climb with every restart, so it stays near the clock. A number that ran ahead of the clock
// makes a profile restored on an empty directory, which takes the time of its start, equal to or
// below the lost one, and readers keep the old list (two lists of one number are an equivocation).
func TestARestartKeepsTheDeviceListAndItsNumber(t *testing.T) {
	a := newV2Peer(t, "a")
	a.start()
	first := ownDeviceListSeq(t, a)
	require.LessOrEqual(t, first, uint64(time.Now().Unix()), "the number is not ahead of the clock")
	for range 3 {
		require.NoError(t, a.api.restartV2())
	}
	require.Equal(t, first, ownDeviceListSeq(t, a), "three restarts changed the number of the list")
}
