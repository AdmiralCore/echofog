package names

import (
	"crypto/sha256"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

var testRelay = [32]byte{9, 9, 9}

type reachParts struct {
	card   func(*objpb.NodeCard)
	relay  [32]byte
	scope  objects.Scope
	entry  string
	secret []byte
}

// reachLink is the invitation link of an account as a reach-only node makes it, with parts the
// test changes.
func reachLink(t *testing.T, account *identity.Account, now time.Time, change ...func(*reachParts)) string {
	t.Helper()
	p := &reachParts{relay: testRelay, scope: objects.ScopeInvite, secret: []byte("0123456789abcdef")}
	for _, c := range change {
		c(p)
	}
	dev, err := identity.NewDevice()
	require.NoError(t, err)
	var device *keys.Signer
	require.NoError(t, dev.WithSeed(func(seed []byte) error {
		device, err = keys.NewEd25519Signer(seed)
		return err
	}))
	devices, err := account.SealSingleDeviceList(dev, 1, now)
	require.NoError(t, err)
	pid := objects.PassID(p.secret)
	hs := sha256.Sum256([]byte("hs"))
	body := &objpb.NodeCard{ProtoVer: 200, HsKey: keys.New(keys.X25519, hs[:]), L1Suites: []uint32{1},
		Flags: objects.FlagUnlisted | objects.FlagInviteScoped, Account: account.Public(), Scope: uint32(p.scope),
		InviteId: pid[:], Devices: devices}
	if p.card != nil {
		p.card(body)
	}
	card, err := objects.SealCard(device, 1, uint64(now.Add(20*24*time.Hour).Unix()), body)
	require.NoError(t, err)
	var anchors []byte
	require.NoError(t, account.WithSigner(func(s *keys.Signer) error {
		anchors, err = objects.SealAnchors(s, 1, uint64(now.Add(20*24*time.Hour).Unix()), []objects.Anchor{{
			Node: p.relay, HS: hs, MaskKey: hs, Operator: 1,
			Addrs: []*objpb.Addr{{Suite: 1, Host: "192.0.2.1", Port: 443, Mask: 1}},
		}})
		return err
	}))
	intro, err := objects.Marshal(&chatpb.LinkIntro{Devices: devices, Prekeys: []byte("prekeys"), Anchors: anchors,
		Queue: &chatpb.QueueRef{Anchor: p.relay[:], Queue: make([]byte, 16), Role: chatpb.QueueRole_QUEUE_ROLE_LINK, NotAfter: uint64(now.Add(24 * time.Hour).Unix())}})
	require.NoError(t, err)
	link, err := objects.EncodeLinkIntro(card, p.secret, nil, intro)
	require.NoError(t, err)
	return objects.WithEntryNode(link, p.entry)
}

func TestReachLeadsThroughOurRelaysAndNamesNoAddress(t *testing.T) {
	w := newWorld(t, func(c *Config) {
		c.IsRelay = func(n [32]byte) bool { return n == testRelay }
		c.EntryLine = func(l string) bool { return l == "reality2-tcp://listed" }
	})
	account, err := identity.FromMnemonic("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	require.NoError(t, err)
	other, err := identity.FromMnemonic("legal winner thank year wave sausage worth useful legal winner thank yellow", "")
	require.NoError(t, err)

	claim := func(link string) uint32 {
		b := w.body("alice")
		b.Findable, b.Reach = true, link
		var raw []byte
		require.NoError(t, account.WithSigner(func(s *keys.Signer) error {
			raw, err = SealClaim(s, b)
			return err
		}))
		return w.srv.Claim(raw).Status
	}

	assert.Equal(t, StatusOK, claim(reachLink(t, account, w.now)))
	assert.Equal(t, StatusOK, claim(reachLink(t, account, w.now, func(p *reachParts) { p.entry = "reality2-tcp://listed" })))

	for what, link := range map[string]string{
		"not a link": "hello",
		"an address": reachLink(t, account, w.now, func(p *reachParts) {
			p.card = func(c *objpb.NodeCard) { c.Addrs = []*objpb.Addr{{Suite: 0x7777, Host: "192.0.2.7", Port: 1}} }
		}),
		"a masking key": reachLink(t, account, w.now, func(p *reachParts) {
			p.card = func(c *objpb.NodeCard) { c.MaskKeys = []*objpb.MaskKey{{Key: keys.New(keys.X25519, make([]byte, 32))}} }
		}),
		"a foreign relay":  reachLink(t, account, w.now, func(p *reachParts) { p.relay = [32]byte{1} }),
		"another's card":   reachLink(t, other, w.now),
		"an unlisted node": reachLink(t, account, w.now, func(p *reachParts) { p.entry = "reality2-tcp://somewhere" }),
	} {
		assert.Equal(t, StatusInvalid, claim(link), what)
	}
}
