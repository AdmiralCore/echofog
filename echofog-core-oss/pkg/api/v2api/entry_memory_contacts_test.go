package v2api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/entrymem"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/stretchr/testify/require"
)

// serverCard is the card of a server at this address.
func serverCard(t *testing.T, name, host string) *objects.Card {
	t.Helper()
	seed := func(what string) []byte {
		h := sha256.Sum256([]byte("entry memory " + name + what))
		return h[:]
	}
	account, err := keys.NewEd25519Signer(seed("account"))
	require.NoError(t, err)
	device, err := keys.NewEd25519Signer(seed("device"))
	require.NoError(t, err)
	x := keys.New(keys.X25519, seed("x25519"))
	sni, err := objects.Marshal(&pb.SuiteParams{Sni: "example.com"})
	require.NoError(t, err)
	now := time.Now()
	until := uint64(now.Add(24 * time.Hour).Unix())
	devices, err := objects.SealDeviceList(account, 1, until, &pb.DeviceList{Devices: []*pb.Device{{Key: device.Public(), Added: uint64(now.Unix())}}})
	require.NoError(t, err)
	env, err := objects.SealCard(device, 1, until, &pb.NodeCard{ProtoVer: 200, HsKey: x, L1Suites: []uint32{1, 2},
		Account: account.Public(), Devices: devices, Scope: uint32(objects.ScopePublic),
		MaskKeys: []*pb.MaskKey{{Key: x, NotAfter: until}},
		Addrs:    []*pb.Addr{{Suite: objects.SuiteReality2QUIC, Host: host, Port: 443, Mask: 1, Params: sni}}, Release: "test"})
	require.NoError(t, err)
	c, err := objects.VerifyCard(env, now)
	require.NoError(t, err)
	return c
}

// fakeNode has a session with every card it holds.
type fakeNode struct {
	servers  []*objects.Card
	contacts map[[32]byte]bool
	dialed   [][32]byte
}

func (f *fakeNode) anchors() [][32]byte { return nil }

func (f *fakeNode) ownServers() map[[32]byte]string {
	out := map[[32]byte]string{}
	for _, c := range f.servers {
		out[c.DeviceID] = entrymem.RoleRelay
	}
	return out
}

func (f *fakeNode) card(_ context.Context, device [32]byte) (*objects.Card, bool) {
	for _, c := range f.servers {
		if c.DeviceID == device {
			return c, true
		}
	}
	return nil, false
}

func (f *fakeNode) isPerson(account [32]byte) bool { return f.contacts[account] }

func accountOf(c *objects.Card) [32]byte { return [32]byte(c.Account.Key()) }

func (f *fakeNode) dial(_ context.Context, entries []bootstrap.Entry) int {
	for _, en := range entries {
		device, _ := deviceOf(en)
		f.dialed = append(f.dialed, device)
	}
	return 0
}

func (f *fakeNode) now() time.Time { return time.Now() }

func keptDevices(e *Entry) (out [][32]byte) {
	for _, r := range e.Remembered() {
		out = append(out, r.Device)
	}
	return out
}

func memoryOver(node *fakeNode, boot *bootstrap.Manager) *Entry {
	return &Entry{boot: boot, mem: entrymem.Open(memoryKV{}, time.Now), kept: node}
}

// The server of a contact is not written down, though this node has a session with it.
func TestTheServerOfAContactIsNotRemembered(t *testing.T) {
	plain, friend := serverCard(t, "plain", "192.0.2.11"), serverCard(t, "friend", "192.0.2.12")
	e := memoryOver(&fakeNode{servers: []*objects.Card{plain, friend}, contacts: map[[32]byte]bool{accountOf(friend): true}}, nil)
	e.Remember(context.Background())
	require.Equal(t, [][32]byte{plain.DeviceID}, keptDevices(e))
}

// A contact added after the record was written is not dialed from the memory, and not marked as failed.
func TestAContactIsNotDialedFromTheMemory(t *testing.T) {
	plain, friend := serverCard(t, "plain", "192.0.2.11"), serverCard(t, "friend", "192.0.2.12")
	node := &fakeNode{servers: []*objects.Card{plain, friend}}
	disk := memoryKV{}
	e := &Entry{mem: entrymem.Open(disk, time.Now), kept: node}
	e.Remember(context.Background())
	require.Len(t, keptDevices(e), 2)
	e.mem = entrymem.Open(disk, time.Now) // a restart: who owns each node is kept too

	node.contacts = map[[32]byte]bool{accountOf(friend): true}
	e.DialRemembered(context.Background())
	require.Equal(t, [][32]byte{plain.DeviceID}, node.dialed)
	for _, r := range e.mem.List() {
		if r.Device == friend.DeviceID {
			require.Zero(t, r.Fails)
		}
	}
}

// A server that only a link named, without consent, is not written down through the sessions either.
func TestASessionWithAnUnconsentedLinkNodeIsNotRemembered(t *testing.T) {
	plain, linked := serverCard(t, "plain", "192.0.2.11"), serverCard(t, "linked", "192.0.2.13")
	boot := bootstrap.OpenManager(bootstrap.ManagerConfig{Now: time.Now})
	_, added, err := boot.AddFromLink("noise3://203.0.113.7:443?mask=" + strings.Repeat("02", 32) + "&device=" + hex.EncodeToString(linked.DeviceID[:]))
	require.NoError(t, err)
	require.True(t, added)
	e := memoryOver(&fakeNode{servers: []*objects.Card{plain, linked}}, boot)
	e.Remember(context.Background())
	require.Equal(t, [][32]byte{plain.DeviceID}, keptDevices(e))
}
