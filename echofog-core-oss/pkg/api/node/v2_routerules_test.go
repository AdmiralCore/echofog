package node

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/keys"
	coreNode "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

func rulesKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	return pub, priv
}

// manifestWithRules seals a release (2 of 3 signatures) whose route_rules is the signed file.
func manifestWithRules(t *testing.T, ss []*keys.Signer, rules []byte) []byte {
	t.Helper()
	rel := &pb.Release{Version: "0.3.1", ReleasedAt: uint64(time.Now().Add(-time.Hour).Unix()), RouteRules: rules}
	raw, err := objects.SealRelease(ss[0], rel.ReleasedAt+86400*30, rel, ss[1])
	require.NoError(t, err)
	return raw
}

func rulesFile(priv ed25519.PrivateKey, seq uint64) []byte {
	body := fmt.Sprintf(`{"seq":%d,"version":"w%d","valid_until":%d,"allowed_cidrs":["198.51.100.0/24"],"tcp_limit":4096}`,
		seq, seq, time.Now().Add(24*time.Hour).Unix())
	return rp.Sign(priv, []byte(body))
}

// startWithRelease starts a peer whose profile trusts three release keys and, when given, a rules key.
func startWithRelease(t *testing.T, name string, rulesKey ed25519.PublicKey) (*coreNode.Runtime, []*keys.Signer) {
	t.Helper()
	ss := []*keys.Signer{listSigner(t, 31), listSigner(t, 32), listSigner(t, 33)}
	body := `{"release":{"keys":["` + hex.EncodeToString(ss[0].Public().Key()) + `","` + hex.EncodeToString(ss[1].Public().Key()) +
		`","` + hex.EncodeToString(ss[2].Public().Key()) + `"]`
	if rulesKey != nil {
		body += `,"rules_key":"` + hex.EncodeToString(rulesKey) + `"`
	}
	body += `}}`
	p := newV2Peer(t, name)
	writeV2NodeJSON(t, p.api, body)
	p.start()
	return runtimeOf(t, p), ss
}

func runtimeOf(t *testing.T, p *v2Peer) *coreNode.Runtime {
	t.Helper()
	p.api.v2l.Lock()
	defer p.api.v2l.Unlock()
	require.NotNil(t, p.api.v2s)
	return p.api.v2s.rt
}

// SURV-8b point 1: the key from the profile turns the signed rules of a manifest on.
func TestV2RulesKeyFromSettingsTakesSignedRules(t *testing.T) {
	pub, priv := rulesKeyPair(t)
	rt, ss := startWithRelease(t, "rulesok", pub)
	require.Equal(t, "builtin-1", rt.RouteRules().Version)
	ok, err := rt.Release().Offer(manifestWithRules(t, ss, rulesFile(priv, 5)))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "w5", rt.RouteRules().Version, "the signed rules of the manifest were not taken")
}

// Fail closed: no rules key (the build's is empty), the rules of a manifest are not taken, however well signed.
func TestV2NoRulesKeyTakesNoRules(t *testing.T) {
	require.Empty(t, buildRouteRulesKey, "the owner's key must not be in the source tree")
	_, priv := rulesKeyPair(t)
	rt, ss := startWithRelease(t, "rulesnone", nil)
	ok, err := rt.Release().Offer(manifestWithRules(t, ss, rulesFile(priv, 5)))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "builtin-1", rt.RouteRules().Version)
}

// Rules signed by another key than the profile's are not taken.
func TestV2RulesOfAnotherKeyAreNotTaken(t *testing.T) {
	pub, _ := rulesKeyPair(t)
	_, otherPriv := rulesKeyPair(t)
	rt, ss := startWithRelease(t, "rulesother", pub)
	_, err := rt.Release().Offer(manifestWithRules(t, ss, rulesFile(otherPriv, 5)))
	require.NoError(t, err)
	require.Equal(t, "builtin-1", rt.RouteRules().Version)
}

func TestRouteRulesKeyResolution(t *testing.T) {
	pub, _ := rulesKeyPair(t)
	good := hex.EncodeToString(pub)
	relKey := listSigner(t, 41).Public().Key()
	cases := []struct {
		name    string
		set     releaseSetting
		wantNil bool
		wantErr bool
	}{
		{"none", releaseSetting{}, true, false},
		{"hex key", releaseSetting{RulesKey: good}, false, false},
		{"spaces are trimmed", releaseSetting{RulesKey: " " + good + " "}, false, false},
		{"not hex", releaseSetting{RulesKey: "zz" + good[2:]}, true, true},
		{"short", releaseSetting{RulesKey: good[:62]}, true, true},
		{"long", releaseSetting{RulesKey: good + "00"}, true, true},
		{"the same as a release key", releaseSetting{RulesKey: hex.EncodeToString(relKey)}, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := routeRulesKey(c.set, relKey)
			if c.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if c.wantNil {
				require.Nil(t, got)
			} else {
				require.Equal(t, pub, got)
			}
		})
	}
}

// A mistyped rules key stops the stack with a clear error: it is a trust root, not a thing to ignore.
func TestV2MistypedRulesKeyStopsTheStart(t *testing.T) {
	p := newV2Peer(t, "rulesbad")
	writeV2NodeJSON(t, p.api, `{"release":{"rules_key":"nothex"}}`)
	err := p.api.StartNode()
	t.Cleanup(p.api.StopNode)
	require.Error(t, err)
	require.False(t, p.api.V2Running(), "the stack ran with a mistyped trust root")
}

// SURV-8b points 2 and 3: the user's network class is a profile setting; the platform is not stronger.
func TestV2NetClassSettingPersistsAndOutranksThePlatform(t *testing.T) {
	p := newV2Peer(t, "netclass")
	p.start()
	rt := runtimeOf(t, p)

	st, err := p.api.GetNetClass()
	require.NoError(t, err)
	require.Equal(t, 2, st.Protocol)
	require.Empty(t, st.Choice)
	require.Equal(t, "wired", st.Effective)

	require.NoError(t, p.api.SetNetClass("mobile"))
	require.Equal(t, rp.NetMobile, rt.NetClass(), "the setting is not applied to the running node")
	set, err := loadV2Settings(p.api.v2Dir())
	require.NoError(t, err)
	require.Equal(t, "mobile", set.NetClass)

	// the platform reports wired; the user said mobile: the user wins
	rt.SetPlatformNetClass(rp.NetWired)
	st, err = p.api.GetNetClass()
	require.NoError(t, err)
	require.Equal(t, "mobile", st.Effective)
	require.Equal(t, "user", st.Source)

	// a restart keeps the choice
	require.NoError(t, p.api.restartV2())
	rt = runtimeOf(t, p)
	require.Equal(t, rp.NetMobile, rt.NetClass(), "a restart lost the network class")

	// automatic: the platform report applies again
	rt.SetPlatformNetClass(rp.NetWired)
	require.NoError(t, p.api.SetNetClass(""))
	st, err = p.api.GetNetClass()
	require.NoError(t, err)
	require.Equal(t, "platform", st.Source)

	// an invalid choice changes nothing
	require.Error(t, p.api.SetNetClass("satellite"))
	set, err = loadV2Settings(p.api.v2Dir())
	require.NoError(t, err)
	require.Empty(t, set.NetClass)
}
