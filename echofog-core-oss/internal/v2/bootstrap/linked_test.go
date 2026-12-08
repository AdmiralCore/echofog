package bootstrap_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
)

func linkLine(host string, port int) string {
	return "noise3://" + host + ":" + strconv.Itoa(port) + "?mask=" + hexM + "&device=" + hexA
}

func linkedManager(t *testing.T, kv store.KV, anonymous bool, custom ...string) *bootstrap.Manager {
	t.Helper()
	s := testSigner(t, 7)
	builtin, err := bootstrap.SealList(s, 10, uint64(testNow.Add(30*24*time.Hour).Unix()), listA+"\n"+listB+"\n")
	if err != nil {
		t.Fatal(err)
	}
	return bootstrap.OpenManager(bootstrap.ManagerConfig{
		Builtin: builtin, Keys: []keys.AKey{s.Public()}, Custom: custom, KV: kv, Anonymous: anonymous,
		Now: func() time.Time { return testNow }, SaveCustom: func([]string) error { return nil },
	})
}

// Condition 5: size and format of the line are checked.
func TestLinkLineRules(t *testing.T) {
	for _, ok := range []string{
		linkLine("203.0.113.7", 443),
		linkLine("node.example.org", 443),
		"reality2-quic://203.0.113.7:443?mask=" + hexM + "&sni=example.org&device=" + hexA,
		"reality2-tcp://[2001:db8::7]:443?mask=" + hexM + "&sni=example.org&device=" + hexA,
	} {
		e, err := bootstrap.LinkLine(ok)
		if err != nil || e.Kind != bootstrap.KindDevice || !e.FromLink {
			t.Fatalf("%q refused: %+v %v", ok, e, err)
		}
	}
	for name, bad := range map[string]string{
		"no device":   "noise3://203.0.113.7:443?mask=" + hexM,
		"card link":   "echofog://join?v=2&card=AAAA",
		"garbage":     "hello",
		"two lines":   linkLine("203.0.113.7", 443) + "\n" + linkLine("203.0.113.8", 443),
		"comment":     "# " + linkLine("203.0.113.7", 443),
		"too long":    linkLine("203.0.113.7", 443) + "&x=" + strings.Repeat("a", 512),
		"loopback":    linkLine("127.0.0.1", 443),
		"loopback v6": linkLine("[::1]", 443),
		"private":     linkLine("192.168.1.1", 443),
		"private 10":  linkLine("10.0.0.1", 443),
		"cgnat":       linkLine("100.64.0.1", 443),
		"link local":  linkLine("169.254.169.254", 443),
		"mapped":      linkLine("[::ffff:127.0.0.1]", 443),
		"unspecified": linkLine("0.0.0.0", 443),
		"multicast":   linkLine("224.0.0.1", 443),
		"localhost":   linkLine("localhost", 443),
		"localhost.":  linkLine("LocalHost.", 443),
		"mdns":        linkLine("router.local", 443),
		"number host": linkLine("2130706433", 443),
		"non ascii":   linkLine("узел.example", 443),
		// reserved and non-unicast ranges
		"class e":            linkLine("240.0.0.1", 443),
		"broadcast":          linkLine("255.255.255.255", 443),
		"benchmarking":       linkLine("198.18.0.1", 443),
		"benchmarking upper": linkLine("198.19.255.1", 443),
		"ietf":               linkLine("192.0.0.8", 443),
		"site local":         linkLine("[fec0::1]", 443),
		"v4 compatible":      linkLine("[::7f00:1]", 443),
		"6to4":               linkLine("[2002:7f00:1::]", 443),
		"nat64":              linkLine("[64:ff9b::7f00:1]", 443),
		// names of a local network
		"internal":      linkLine("foo.internal", 443),
		"lan":           linkLine("router.lan", 443),
		"home arpa":     linkLine("x.home.arpa", 443),
		"home arpa dot": linkLine("X.Home.Arpa.", 443),
		"localhost dom": linkLine("localhost.localdomain", 443),
	} {
		if _, err := bootstrap.LinkLine(bad); err == nil {
			t.Errorf("%s accepted: %q", name, bad)
		}
	}
}

// Condition 1: a node from a link is added beside the signed list and the user's entries.
func TestLinkedAddsAndNeverDisplaces(t *testing.T) {
	kv := newMemKV()
	own := "noise3://198.51.100.9:443?mask=" + hexM
	m := linkedManager(t, kv, false, own)
	before := len(m.Entries())
	for i := range bootstrap.LinkedMax + 2 {
		if _, added, err := m.AddFromLink(linkLine("203.0.113.7", 1000+i)); err != nil || !added {
			t.Fatalf("add %d: %v %v", i, added, err)
		}
	}
	es := m.Entries()
	if len(es) != before+bootstrap.LinkedMax {
		t.Fatalf("%d entries, want %d beside the %d old ones", len(es), bootstrap.LinkedMax, before)
	}
	if es[0].Line != own || !es[1].Builtin || !es[2].Builtin {
		t.Fatalf("the official or the user's entries moved: %+v", es[:3])
	}
	if got := m.Linked(); len(got) != bootstrap.LinkedMax || got[0].Entry.Line != linkLine("203.0.113.7", 1002) {
		t.Fatalf("the oldest did not leave: %d", len(got))
	}
	if m.Listed(linkLine("203.0.113.7", 1005)) {
		t.Fatal("a node from a link became a user's own entry")
	}
	// a line the signed list or the user already names is not doubled
	if _, added, err := m.AddFromLink(listB); err != nil || added {
		t.Fatalf("a listed line was added again: %v %v", added, err)
	}
	// kept across a restart
	again := linkedManager(t, kv, false, own)
	if len(again.Linked()) != bootstrap.LinkedMax || !again.Linked()[0].FromLink {
		t.Fatalf("lost after restart: %+v", again.Linked())
	}
}

// Condition 4: the node is marked and one call removes it.
func TestLinkedIsMarkedAndRemovable(t *testing.T) {
	kv := newMemKV()
	m := linkedManager(t, kv, false)
	line := linkLine("203.0.113.7", 443)
	if _, _, err := m.AddFromLink(line); err != nil {
		t.Fatal(err)
	}
	es := m.Entries()
	if last := es[len(es)-1]; !last.FromLink || last.Builtin {
		t.Fatalf("not marked: %+v", last)
	}
	if err := m.RemoveCustom(line); err != nil {
		t.Fatal(err)
	}
	if len(m.Linked()) != 0 || len(linkedManager(t, kv, false).Linked()) != 0 {
		t.Fatal("still there after removal")
	}
}

// Condition 5: garbage is not stored.
func TestLinkedGarbageIsNotStored(t *testing.T) {
	kv := newMemKV()
	m := linkedManager(t, kv, false)
	if _, added, err := m.AddFromLink(linkLine("127.0.0.1", 443)); err == nil || added {
		t.Fatal("a loopback line was stored")
	}
	if len(m.Linked()) != 0 {
		t.Fatal("stored in memory")
	}
	rows, _ := kv.Scan(nil, 0)
	for _, r := range rows {
		if strings.Contains(string(r.Value), "127.0.0.1") {
			t.Fatal("stored on disk")
		}
	}
}

// Condition 2: anonymous mode neither stores, dials nor hands out a node from a link.
func TestLinkedIgnoredWhenAnonymous(t *testing.T) {
	kv := newMemKV()
	line := linkLine("203.0.113.7", 443)
	if _, _, err := linkedManager(t, kv, false).AddFromLink(line); err != nil {
		t.Fatal(err)
	}
	m := linkedManager(t, kv, true)
	for _, e := range m.Entries() {
		if e.FromLink {
			t.Fatal("a stored node from a link is dialed in anonymous mode")
		}
	}
	if _, added, _ := m.AddFromLink(linkLine("203.0.113.8", 443)); added {
		t.Fatal("stored in anonymous mode")
	}
	if got := m.ShareLine(); got != "" {
		t.Fatalf("a link names an entry node in anonymous mode: %q", got)
	}
}

// Condition 3: the country rules apply: the dial is not the user's own explicit one.
func TestLinkedEntryStaysUnderThePolicy(t *testing.T) {
	e, err := bootstrap.LinkLine(linkLine("203.0.113.7", 443))
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{err: node.ErrNoDomesticEntry}
	bootstrap.New(h, []bootstrap.Entry{e}, nil).Run(context.Background())
	if len(h.opts) != 1 || h.opts[0].Explicit || h.opts[0].EntryNode {
		t.Fatalf("a node from a link got the exemption of a user's entry: %+v", h.opts)
	}
}

func TestShareLineIsOfTheOfficialListOnly(t *testing.T) {
	own := "noise3://198.51.100.9:443?mask=" + hexM + "&device=" + hexA
	if got := linkedManager(t, newMemKV(), false, own).ShareLine(); got != listB {
		t.Fatalf("share %q", got)
	}
	m := linkedManager(t, newMemKV(), false, own)
	for _, o := range m.Builtin() {
		if err := m.SetBuiltinEnabled(o.Index, false); err != nil {
			t.Fatal(err)
		}
	}
	// the user's own entries are promised to stay in the profile: they never go into a link
	if got := m.ShareLine(); got != "" {
		t.Fatalf("an own entry went into a link: %q", got)
	}
}

// The consent to dial the node of a link is for that node and survives a restart.
func TestConsentToALinkedNodeIsKept(t *testing.T) {
	kv := newMemKV()
	m := linkedManager(t, kv, false)
	a, b := linkLine("203.0.113.7", 443), linkLine("203.0.113.8", 443)
	for _, l := range []string{a, b} {
		if _, _, err := m.AddFromLink(l); err != nil {
			t.Fatal(err)
		}
	}
	if !m.NeedsConsent(a) || !m.NeedsConsent(b) {
		t.Fatal("a new node from a link needs consent")
	}
	if e, err := m.Consent(a); err != nil || !e.Consented {
		t.Fatalf("consent: %+v %v", e.Consented, err)
	}
	again := linkedManager(t, kv, false)
	if again.NeedsConsent(a) || !again.NeedsConsent(b) {
		t.Fatal("the consent was not kept, or spread to another node")
	}
	if _, err := again.Consent(linkLine("203.0.113.9", 443)); err == nil {
		t.Fatal("consent to a node that came with no link")
	}
}
