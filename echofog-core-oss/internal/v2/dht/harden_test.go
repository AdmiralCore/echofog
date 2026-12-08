package dht

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

type livePinger struct{ calls int }

func (p *livePinger) Ping(ctx context.Context, card *objects.Card) error { p.calls++; return nil }

type deadPinger struct{ dead bool }

func (p *deadPinger) Ping(ctx context.Context, card *objects.Card) error {
	if p.dead {
		return errors.New("no answer")
	}
	return nil
}

// 50 hostile nodes of one /16 (each in its own /24, so the per-/24 rule does not stop them) may take
// the free places of a bucket. When the bucket is full, nodes of other networks take the places of the ones
// that fail a ping, and a third node of that /16 does not come back.
func TestHardenSixteenPerBucket(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tbl, err := Open(Config{Self: testSelf, Now: func() time.Time { return now }, Pinger: &deadPinger{dead: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tbl.Stop)
	var evil, honest []*objects.Card
	for i := 0; i < 50; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(1000+i), now, testAddr(fmt.Sprintf("77.9.%d.1", i), 443))
		if tbl.AddFromCard(c) {
			evil = append(evil, c)
		}
	}
	if len(evil) != K {
		t.Fatalf("a bucket with room took %d of them, want %d", len(evil), K)
	}
	for i := 0; i < K-2; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(100+i), now, testAddr(fmt.Sprintf("%d.1.0.1", 40+i), 443))
		now = now.Add(time.Second) // the oldest is checked first: the newcomers must not tie with it
		tbl.AddFromSession(c)
		honest = append(honest, c)
	}
	left := 0
	for _, c := range evil {
		if tbl.Has(DeviceID(c.DeviceID)) {
			left++
		}
	}
	if left != 2 {
		t.Fatalf("%d hostile entries of one /16 left in the full bucket, want 2", left)
	}
	for i, c := range honest {
		if !tbl.Has(DeviceID(c.DeviceID)) {
			t.Fatalf("honest entry %d is gone", i)
		}
	}
	more := cardInBucket(t, testSelf, 0, 5000, now, testAddr("77.9.200.1", 443))
	if tbl.AddFromCard(more) {
		t.Fatal("the full bucket took a third node of the same /16")
	}
}

// 18 keys of one attacker with made-up addresses of many networks, each on a session, push out no live entry
// of a full bucket: whoever opens a session has no say in who leaves. When an entry later fails its ping, one
// of the newcomers that were kept aside takes the free place.
func TestHardenSessionsEvictNothingLive(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	pg := &deadPinger{}
	tbl, err := Open(Config{Self: testSelf, Now: func() time.Time { return now }, Pinger: pg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tbl.Stop)
	var own, more []*objects.Card
	for i := 0; i < K; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(300+i), now, testAddr(fmt.Sprintf("77.9.%d.1", i), 443))
		if !tbl.AddFromSession(c) {
			t.Fatalf("own %d rejected", i)
		}
		own = append(own, c)
	}
	for i := 0; i < 18; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(3000+i), now, testAddr(fmt.Sprintf("%d.3.0.1", 90+i), 443))
		tbl.AddFromSession(c)
		more = append(more, c)
	}
	for i, c := range own {
		if !tbl.Has(DeviceID(c.DeviceID)) {
			t.Fatalf("live entry %d was pushed out by a session", i)
		}
	}

	pg.dead = true
	now = now.Add(24 * time.Hour)
	tbl.Prune(context.Background())
	back := 0
	for _, c := range more {
		if tbl.Has(DeviceID(c.DeviceID)) {
			back++
		}
	}
	if back != 1 {
		t.Fatalf("%d newcomers took the place of the one dead entry, want 1", back)
	}
}

// Cards of other networks that nobody has talked to (a FIND_NODE answer) do not push out live entries of a bucket
// held by one /16: anybody can sign cards with made-up addresses.
func TestHardenUnverifiedCardsEvictNothing(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	pg := &livePinger{}
	tbl, err := Open(Config{Self: testSelf, Now: func() time.Time { return now }, Pinger: pg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tbl.Stop)
	var own []*objects.Card
	for i := 0; i < K; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(300+i), now, testAddr(fmt.Sprintf("77.9.%d.1", i), 443))
		if !tbl.AddFromSession(c) {
			t.Fatalf("own %d rejected", i)
		}
		own = append(own, c)
	}
	for i := 0; i < 18; i++ {
		tbl.AddFromCard(cardInBucket(t, testSelf, 0, uint64(3000+i), now, testAddr(fmt.Sprintf("%d.3.0.1", 90+i), 443)))
	}
	for i, c := range own {
		if !tbl.Has(DeviceID(c.DeviceID)) {
			t.Fatalf("live entry %d was pushed out by an unverified card", i)
		}
	}
}

// Private, shared (CGNAT) and loopback space are not one network.
func TestHardenPrivateRangesExempt(t *testing.T) {
	for _, host := range []string{"10.9.%d.1", "192.168.%d.1", "100.64.%d.1"} {
		now := time.Unix(1_700_000_000, 0)
		tbl := newTable(t, nil, &now)
		for i := 0; i < K-1; i++ {
			c := cardInBucket(t, testSelf, 0, uint64(100+i), now, testAddr(fmt.Sprintf(host, i), 443))
			if !tbl.AddFromCard(c) {
				t.Fatalf("%s: node %d rejected", host, i)
			}
		}
		last := cardInBucket(t, testSelf, 0, 900, now, testAddr("40.1.0.1", 443))
		if !tbl.AddFromCard(last) {
			t.Fatalf("%s: the last place was refused", host)
		}
		more := cardInBucket(t, testSelf, 0, 901, now, testAddr("41.1.0.1", 443))
		tbl.AddFromCard(more)
		for i := 0; i < K-1; i++ {
			if c := cardInBucket(t, testSelf, 0, uint64(100+i), now, testAddr(fmt.Sprintf(host, i), 443)); !tbl.Has(DeviceID(c.DeviceID)) {
				t.Fatalf("%s: node %d was given up for another network", host, i)
			}
		}
	}
}

// A network whose nodes all lie in one /16 (a pilot, one hoster, a LAN, a testbed) finds its records.
func TestHardenOneSixteenNetworkFinds(t *testing.T) {
	for _, size := range []int{1, 2, 3, 4, 5, 8, 20, 40} {
		found := 0
		for seed := int64(1); seed <= 12; seed++ {
			rnd := newRand(seed)
			net := newFakeNetAt(t, size, size, rnd, func(i int) string { return fmt.Sprintf("77.9.%d.1", i) })
			sg := seededSigner(t, 4300+uint64(seed))
			rec := hint(t, sg, 7, srvNow.Add(time.Hour))
			if _, err := newTestClient(t, net, 7500, rnd, nil).Put(ctxT(t), rec); err != nil {
				t.Logf("size %d seed %d: Put: %v", size, seed, err)
				continue
			}
			env, err := newTestClient(t, net, 7501, rnd, nil).Get(ctxT(t), objects.LabelMailboxHint, signerID(sg))
			if err != nil || env.Seq != 7 {
				t.Logf("size %d seed %d: %v", size, seed, err)
				continue
			}
			found++
		}
		if found != 12 {
			t.Errorf("size %d: found %d of 12", size, found)
		}
	}
}

// A full bucket of live old nodes keeps them: new nodes never push them out (Kademlia).
func TestHardenLiveOldNodesStay(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	pg := &livePinger{}
	tbl, err := Open(Config{Self: testSelf, Now: func() time.Time { return now }, Pinger: pg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tbl.Stop)
	var old []*objects.Card
	for i := 0; i < K; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(200+i), now, testAddr(fmt.Sprintf("%d.2.0.1", 60+i), 443))
		if !tbl.AddFromCard(c) {
			t.Fatalf("old %d rejected", i)
		}
		old = append(old, c)
	}
	for i := 0; i < 50; i++ {
		c := cardInBucket(t, testSelf, 0, uint64(2000+i), now, testAddr(fmt.Sprintf("10.9.%d.1", i), 443))
		tbl.AddFromCard(c)
	}
	for i, c := range old {
		if !tbl.Has(DeviceID(c.DeviceID)) {
			t.Fatalf("live old entry %d was pushed out", i)
		}
	}
}

// Records of another signer, expired ones and ones with a lifetime beyond the label's maximum are
// never an answer; a rolled-back seq is refused by the reader memory.
func TestHardenRecordChecks(t *testing.T) {
	sg := seededSigner(t, 4001)
	other := seededSigner(t, 4002)
	now := srvNow
	ok := hintRecord(t, sg, 3, now.Add(time.Hour))
	if _, err := acceptRecord(objects.LabelMailboxHint, signerID(sg), ok, now, nil); err != nil {
		t.Fatalf("valid record refused: %v", err)
	}
	if _, err := acceptRecord(objects.LabelMailboxHint, signerID(other), ok, now, nil); err == nil {
		t.Fatal("record of another signer accepted")
	}
	old := hintRecord(t, sg, 3, now.Add(-10*time.Minute))
	if _, err := acceptRecord(objects.LabelMailboxHint, signerID(sg), old, now, nil); err == nil {
		t.Fatal("expired record accepted")
	}
	far := hintRecord(t, sg, 3, now.Add(10*24*time.Hour))
	if _, err := acceptRecord(objects.LabelMailboxHint, signerID(sg), far, now, nil); err == nil {
		t.Fatal("record valid for far longer than the label allows accepted")
	}
	forged := append([]byte(nil), ok...)
	forged[len(forged)-1] ^= 1
	if _, err := acceptRecord(objects.LabelMailboxHint, signerID(sg), forged, now, nil); err == nil {
		t.Fatal("record with a broken signature accepted")
	}
	m := NewMemory(nil)
	if err := m.Accept(objects.LabelMailboxHint, signerID(sg), 5); err != nil {
		t.Fatal(err)
	}
	if err := m.Accept(objects.LabelMailboxHint, signerID(sg), 4); !errors.Is(err, ErrRollback) {
		t.Fatalf("rollback of seq: %v", err)
	}
}

// The request budget of a peer is shared by all its sessions.
func TestHardenPeerRequestBudget(t *testing.T) {
	s, err := NewServer(ServerConfig{Self: testSelf, Now: func() time.Time { return srvNow }})
	if err != nil {
		t.Fatal(err)
	}
	dev := [32]byte{9}
	allowed := 0
	for i := 0; i < 500; i++ {
		var sid [16]byte
		sid[0], sid[1] = byte(i), byte(i>>8)
		if s.AllowFrom(dev, sid, srvNow) {
			allowed++
		}
	}
	if allowed > RequestBurst {
		t.Fatalf("one device got %d requests across sessions, burst is %d", allowed, RequestBurst)
	}
	// another device is not affected
	if !s.AllowFrom([32]byte{10}, [16]byte{1}, srvNow) {
		t.Fatal("another device was refused")
	}
}

// A record held by one path only is not an answer for a label that needs two paths to agree.
func TestHardenSinglePathRecordIsNotAccepted(t *testing.T) {
	if !RequiresPathAgreement(objects.LabelMailboxHint) || !RequiresPathAgreement(objects.LabelAnchors) {
		t.Fatal("mailbox-hint and anchors need path agreement")
	}
	rnd := newRand(5)
	net := newFakeNet(t, 80, 40, false, rnd)
	sg := seededSigner(t, 4100)
	rec := hint(t, sg, 5, srvNow.Add(time.Hour))
	reader := newTestClient(t, net, 7300, rnd, nil)
	// the record sits on one node only: whichever path reaches it is the only one that saw it
	key := dayKey(objects.LabelMailboxHint, sg, srvNow)
	net.storeOn(t, rec, func(i int) bool { return net.nodes[i] == net.ranked(key)[0] })
	_, err := reader.Get(ctxT(t), objects.LabelMailboxHint, signerID(sg))
	if err == nil {
		t.Fatal("a record only one path returned was accepted")
	}
}

// With two or more paths agreeing, a record is found at 30 % hostile nodes.
func TestHardenAgreedRecordFoundAmongHostile(t *testing.T) {
	for _, seed := range []int64{11, 12, 13} {
		rnd := newRand(seed)
		net := newFakeNet(t, 90, 45, false, rnd)
		sg := seededSigner(t, 4200+uint64(seed))
		rec := hint(t, sg, 7, srvNow.Add(time.Hour))
		net.setModes(rnd, 30, liarDeny, dead)
		if _, err := newTestClient(t, net, 7400, rnd, nil).Put(ctxT(t), rec); err != nil {
			t.Fatalf("seed %d: Put: %v", seed, err)
		}
		env, err := newTestClient(t, net, 7401, rnd, nil).Get(ctxT(t), objects.LabelMailboxHint, signerID(sg))
		if err != nil || env.Seq != 7 {
			t.Fatalf("seed %d: %v %v", seed, env, err)
		}
	}
}

// Cards in the answers of a lookup take no place in the table: only a node that has answered us itself, on a
// session, gets one. A newer card of a node already held replaces the old one.
func TestHardenCardsFromAnswersTakeNoPlace(t *testing.T) {
	rnd := newRand(72)
	net := newFakeNet(t, 80, 40, true, rnd)
	reader := newTestClient(t, net, 7910, rnd, nil)
	before := reader.table.Len()
	if _, err := reader.FindNode(ctxT(t), [32]byte{0x42}); err != nil {
		t.Fatal(err)
	}
	if n := reader.table.Len(); n != before {
		t.Fatalf("the answers put %d new cards into the table", n-before)
	}

	now := time.Unix(1_700_000_000, 0)
	tbl := newTable(t, nil, &now)
	held := buildCard(t, 500, 1, now, objects.ScopePublic, 0, testAddr("40.1.0.1", 443))
	tbl.AddFromSession(held)
	client, err := NewClient(ClientConfig{Self: testSelf, Table: tbl, Transport: &endlessTransport{}})
	if err != nil {
		t.Fatal(err)
	}
	client.cfg.Learn(buildCard(t, 500, 2, now, objects.ScopePublic, 0, testAddr("40.2.0.1", 443)))
	if c := tbl.Card(DeviceID(held.DeviceID)); c == nil || c.Addrs()[0].GetHost() != "40.2.0.1" {
		t.Fatal("the newer card of a held node did not replace the old one")
	}
}

// A newcomer whose address got taken while the dead entry was being checked does not get the place; the newest
// node kept aside that still fits does.
func TestHardenSpareTakesThePlaceTheNewcomerCannot(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	pg := &hookPinger{}
	tbl, err := Open(Config{Self: testSelf, Now: func() time.Time { return now }, Pinger: pg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tbl.Stop)
	for i := 0; i < K; i++ {
		if !tbl.AddFromSession(cardInBucket(t, testSelf, 0, uint64(300+i), now, testAddr(fmt.Sprintf("%d.4.0.1", 60+i), 443))) {
			t.Fatalf("own %d rejected", i)
		}
	}
	aside := cardInBucket(t, testSelf, 0, 4000, now, testAddr("90.4.0.1", 443))
	tbl.AddFromSession(aside)
	if tbl.Has(DeviceID(aside.DeviceID)) {
		t.Fatal("a newcomer got into a full bucket of live nodes")
	}

	newcomer := cardInBucket(t, testSelf, 0, 4001, now, testAddr("91.4.0.1", 443))
	pg.fail = func() { tbl.AddFromSession(cardInBucket(t, testSelf, 1, 4002, now, testAddr("91.4.0.1", 443))) }
	tbl.AddFromSession(newcomer)
	if tbl.Has(DeviceID(newcomer.DeviceID)) {
		t.Fatal("two entries share an address")
	}
	if !tbl.Has(DeviceID(aside.DeviceID)) {
		t.Fatal("the place of the dead entry stayed empty although a node was kept aside")
	}
}

// hookPinger answers until fail is set; the next ping runs it once and fails.
type hookPinger struct{ fail func() }

func (p *hookPinger) Ping(context.Context, *objects.Card) error {
	if p.fail == nil {
		return nil
	}
	f := p.fail
	p.fail = nil
	f()
	return errors.New("no answer")
}
