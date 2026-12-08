package node_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	rp "github.com/echofog/echofog-core/internal/v2/routepolicy"
)

type rulesRig struct {
	n      *testNode
	pub    ed25519.PublicKey
	priv   ed25519.PrivateKey
	nextAt time.Duration
}

func newRulesRig(t *testing.T, withKey bool) (*rulesRig, *testNode) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ss := releaseSigners(t)
	n := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.ReleaseKeys = releaseKeysOf(ss)
		if withKey {
			c.RouteRulesKey = pub
		}
	})
	return &rulesRig{pub: pub, priv: priv, nextAt: 10 * time.Hour}, n
}

func rulesBody(seq uint64, validIn time.Duration, extra string) []byte {
	return []byte(fmt.Sprintf(`{"seq":%d,"version":"r%d","valid_until":%d,"allowed_cidrs":["198.51.100.0/24"]%s}`,
		seq, seq, time.Now().Add(validIn).Unix(), extra))
}

// manifestWith seals a release whose route_rules is rules; each call is newer than the last.
func (g *rulesRig) manifestWith(t *testing.T, rules []byte) []byte {
	t.Helper()
	ss := releaseSigners(t)
	g.nextAt -= time.Hour
	rel := &pb.Release{Version: "0.3.1", ReleasedAt: uint64(time.Now().Add(-g.nextAt).Unix()), RouteRules: rules}
	raw, err := objects.SealRelease(ss[0], rel.ReleasedAt+86400*30, rel, ss[1])
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

var entryIP = netip.MustParseAddr("198.51.100.9")

func TestManifestRulesChangeTheDecision(t *testing.T) {
	t.Parallel()
	g, n := newRulesRig(t, true)
	if n.rt.RouteRules().Version != "builtin-1" || n.rt.RouteRules().HasVerifiedEntries() {
		t.Fatal("the built-in table is not the start")
	}
	if node.DecideOf(n.rt, "US", rp.DestForeign).TCPLimit != 0 {
		t.Fatal("the built-in row has no limit")
	}
	file := rp.Sign(g.priv, rulesBody(7, 24*time.Hour, `,"tcp_limit":4096`))
	if ok, err := n.rt.Release().Offer(g.manifestWith(t, file)); err != nil || !ok {
		t.Fatalf("Offer: %v, %v", ok, err)
	}
	rules := n.rt.RouteRules()
	if rules.Version != "r7" || !rules.EntryAllowed("RU", rp.NetMobile, entryIP) {
		t.Fatalf("the table is not the manifest's: %q", rules.Version)
	}
	if got := node.DecideOf(n.rt, "US", rp.DestForeign).TCPLimit; got != 4096 {
		t.Fatalf("the decision did not change: tcp limit %d", got)
	}
}

func TestManifestRulesRefusals(t *testing.T) {
	t.Parallel()
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	cases := []struct {
		name    string
		withKey bool
		file    func(g *rulesRig) []byte
	}{
		{"unsigned", true, func(g *rulesRig) []byte { return rulesBody(7, time.Hour, "") }},
		{"another key", true, func(g *rulesRig) []byte { return rp.Sign(otherPriv, rulesBody(7, time.Hour, "")) }},
		{"expired", true, func(g *rulesRig) []byte { return rp.Sign(g.priv, rulesBody(7, -time.Minute, "")) }},
		{"no rules key configured", false, func(g *rulesRig) []byte { return rp.Sign(g.priv, rulesBody(7, time.Hour, "")) }},
		{"oversized", true, func(g *rulesRig) []byte {
			return rp.Sign(g.priv, rulesBody(7, time.Hour, `,"x":"`+strings.Repeat("a", rp.MaxManifestRules)+`"`))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, n := newRulesRig(t, c.withKey)
			if ok, err := n.rt.Release().Offer(g.manifestWith(t, c.file(g))); err != nil || !ok {
				t.Fatalf("the manifest itself is fine: %v, %v", ok, err)
			}
			if n.rt.RouteRules().Version != "builtin-1" {
				t.Fatalf("the table is %q: a refused file changed it", n.rt.RouteRules().Version)
			}
		})
	}
}

func TestManifestRulesRollbackKeepsTheLastGood(t *testing.T) {
	t.Parallel()
	g, n := newRulesRig(t, true)
	good := rp.Sign(g.priv, rulesBody(7, time.Hour, ""))
	if err := node.OfferRouteRules(n.rt, good); err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := node.OfferRouteRules(n.rt, rp.Sign(g.priv, rulesBody(6, time.Hour, ""))); err == nil {
		t.Fatal("a lower seq was accepted")
	}
	if n.rt.RouteRules().Version != "r7" {
		t.Fatal("a refusal dropped the last good table")
	}
	if err := node.OfferRouteRules(n.rt, rp.Sign(g.priv, rulesBody(7, time.Hour, ""))); err != nil {
		t.Fatalf("an equal seq is a reload: %v", err)
	}
	if err := node.OfferRouteRules(n.rt, rp.Sign(g.priv, rulesBody(8, time.Hour, ""))); err != nil || n.rt.RouteRules().Version != "r8" {
		t.Fatalf("a newer seq: %v", err)
	}
}

func TestManifestRulesSwapIsRaceFree(t *testing.T) {
	t.Parallel()
	g, n := newRulesRig(t, true)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = node.DecideOf(n.rt, "RU", rp.DestForeign)
				_ = n.rt.RouteRules().HasVerifiedEntries()
			}
		}()
	}
	for s := uint64(1); s <= 20; s++ {
		_ = node.OfferRouteRules(n.rt, rp.Sign(g.priv, rulesBody(s, time.Hour, "")))
	}
	wg.Wait()
}

func TestNetClassSources(t *testing.T) {
	t.Parallel()
	n := newTestNode(t, cards.Hidden, false, nil, nil)
	rt := n.rt
	if rt.NetClass().Effective() != rp.NetWired || rt.NetClassSource() != rp.NetSourceNone {
		t.Fatal("nothing set: wired, no source")
	}
	rt.SetPlatformNetClass(rp.NetMobile)
	if rt.NetClass() != rp.NetMobile || rt.NetClassSource() != rp.NetSourcePlatform {
		t.Fatalf("platform report: %v %v", rt.NetClass(), rt.NetClassSource())
	}
	rt.SetNetClass(rp.NetWired) // the user's setting beats the platform
	rt.SetPlatformNetClass(rp.NetMobile)
	if rt.NetClass() != rp.NetWired || rt.NetClassSource() != rp.NetSourceUser {
		t.Fatalf("user setting: %v %v", rt.NetClass(), rt.NetClassSource())
	}
	rt.ClearNetClass()
	if rt.NetClass() != rp.NetMobile || rt.NetClassSource() != rp.NetSourcePlatform {
		t.Fatalf("cleared: %v %v", rt.NetClass(), rt.NetClassSource())
	}
}
