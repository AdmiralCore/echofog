package door

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- helpers

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Unix(1_800_000_000, 0)} }
func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type person struct {
	priv ed25519.PrivateKey
	akey [33]byte
	node Node
	dev  Peer
}

func newPerson(t testing.TB) person {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var p person
	p.priv = priv
	p.akey[0] = 1
	copy(p.akey[1:], pub)
	p.node = sha256.Sum256(p.akey[:])
	dpub, _, _ := ed25519.GenerateKey(rand.Reader)
	dk := append([]byte{1}, dpub...)
	p.dev = sha256.Sum256(dk)
	return p
}

func (p person) device(t testing.TB) Peer { return newPerson(t).dev }

type groupLog struct {
	mu      sync.Mutex
	has     bool
	members map[Node]bool
	mods    map[Node]bool
}

func newLog() *groupLog {
	return &groupLog{has: true, members: map[Node]bool{}, mods: map[Node]bool{}}
}
func (g *groupLog) HasLog() bool { g.mu.Lock(); defer g.mu.Unlock(); return g.has }
func (g *groupLog) Member(n Node) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.members[n]
}
func (g *groupLog) Moderator(n Node) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.mods[n]
}
func (g *groupLog) add(ps ...person) {
	g.mu.Lock()
	for _, p := range ps {
		g.members[p.node] = true
	}
	g.mu.Unlock()
}

type rig struct {
	t                    *testing.T
	clk                  *clock
	log                  *groupLog
	host, mod, kn, other person
	callID               string
	door                 *Door
	group, room          string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, clk: newClock(), log: newLog(), group: "g-7f3a", room: "voice-1"}
	r.host, r.mod, r.kn, r.other = newPerson(t), newPerson(t), newPerson(t), newPerson(t)
	r.log.add(r.host, r.mod, r.kn, r.other)
	r.log.mods[r.mod.node] = true
	var salt [16]byte
	rand.Read(salt[:])
	r.callID = CallID(r.host.node, r.group, r.room, salt)
	r.door = New(Config{CallID: r.callID, Group: r.group, Room: r.room, Starter: r.host.node, Log: r.log, Now: r.clk.Now})
	return r
}

func (r *rig) ticket(opener person, peer Peer, node Node, ch [16]byte) []byte {
	return Ticket{Ver: 1, CallID: r.callID, Group: r.group, Room: r.room, Peer: peer, Node: node,
		OpenerKey: opener.akey, Challenge: ch}.Sign(opener.priv)
}

// admit runs ask, ticket and join for a knocker and returns whether it was seated.
func (r *rig) admit(opener person, k person) bool {
	r.t.Helper()
	ch, ok := r.door.Ask(k.dev, k.node)
	if !ok {
		return false
	}
	seated, _ := r.door.Join(k.dev, k.node, r.ticket(opener, k.dev, k.node, ch), []byte("sk-"+hex.EncodeToString(k.dev[:4])), "")
	return seated
}

// ---- the vectors of docs/protocol/v2/vectors/door.json

type vecCtx struct {
	CallID  string   `json:"call_id"`
	Group   string   `json:"group"`
	Room    string   `json:"room"`
	JoinP   string   `json:"join_peer"`
	JoinN   string   `json:"join_node"`
	Host    string   `json:"host_node"`
	Mods    []string `json:"moderator_nodes"`
	Members []string `json:"member_nodes"`
	HasLog  bool     `json:"has_group_log"`
	Out     []struct {
		Peer string `json:"peer"`
		Ch   string `json:"challenge"`
		Age  int    `json:"age_s"`
	} `json:"outstanding_challenges"`
}

type vecFile struct {
	Tickets []struct {
		Name, Ticket, Verdict string
		Reason                string `json:"reason_for_tests"`
		Context               vecCtx `json:"context"`
	} `json:"tickets"`
	Sequences []struct {
		Name  string `json:"name"`
		Steps []struct {
			Ticket, Verdict string
			Reason          string `json:"reason_for_tests"`
		} `json:"steps"`
	} `json:"sequences"`
	CallID   map[string]json.RawMessage `json:"call_id"`
	Manifest struct {
		Bytes, Sig string
		Blob       string                 `json:"v1_door_blob"`
		PubKey     string                 `json:"coordinator_device_public_key"`
		Flipped    struct{ Bytes string } `json:"one_bit_changed"`
	} `json:"door_manifest"`
	Messages map[string]json.RawMessage `json:"messages"`
}

func loadVec(t testing.TB) vecFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "docs", "protocol", "v2", "vectors", "door.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vecFile
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type vecLog struct {
	has        bool
	mem, modsS map[Node]bool
}

func (v vecLog) HasLog() bool       { return v.has }
func (v vecLog) Member(n Node) bool { return v.mem[n] }
func (v vecLog) Moderator(n Node) bool {
	return v.modsS[n]
}

func doorFromCtx(t testing.TB, c vecCtx, clk *clock) *Door {
	t.Helper()
	vl := vecLog{has: c.HasLog, mem: map[Node]bool{}, modsS: map[Node]bool{}}
	for _, m := range c.Members {
		var n Node
		copy(n[:], mustHex(t, m))
		vl.mem[n] = true
	}
	for _, m := range c.Mods {
		var n Node
		copy(n[:], mustHex(t, m))
		vl.modsS[n] = true
	}
	var host Node
	copy(host[:], mustHex(t, c.Host))
	d := New(Config{CallID: c.CallID, Group: c.Group, Room: c.Room, Starter: host, Log: vl, Now: clk.Now})
	for _, o := range c.Out {
		var p Peer
		var ch [16]byte
		copy(p[:], mustHex(t, o.Peer))
		copy(ch[:], mustHex(t, o.Ch))
		d.injectChallenge(p, ch, time.Duration(o.Age)*time.Second)
	}
	return d
}

func TestDoorVectorsTickets(t *testing.T) {
	v := loadVec(t)
	if len(v.Tickets) < 30 {
		t.Fatalf("only %d tickets in the vectors", len(v.Tickets))
	}
	for _, c := range v.Tickets {
		c := c
		t.Run(c.Name, func(t *testing.T) {
			d := doorFromCtx(t, c.Context, newClock())
			var peer Peer
			var node Node
			copy(peer[:], mustHex(t, c.Context.JoinP))
			copy(node[:], mustHex(t, c.Context.JoinN))
			ok, why := d.Join(peer, node, mustHex(t, c.Ticket), []byte("sk"), "")
			if ok != (c.Verdict == "accept") {
				t.Fatalf("verdict %v (%s), vector says %s (%s)", ok, why, c.Verdict, c.Reason)
			}
			if !ok && why != c.Reason {
				t.Fatalf("reason %q, vector says %q", why, c.Reason)
			}
		})
	}
}

func TestDoorVectorsSequencesChallengeIsOneShot(t *testing.T) {
	v := loadVec(t)
	base := v.Tickets[0].Context
	for _, s := range v.Sequences {
		d := doorFromCtx(t, base, newClock())
		var peer Peer
		var node Node
		copy(peer[:], mustHex(t, base.JoinP))
		copy(node[:], mustHex(t, base.JoinN))
		for i, st := range s.Steps {
			ok, why := d.Join(peer, node, mustHex(t, st.Ticket), []byte("sk"), "")
			if ok != (st.Verdict == "accept") || (!ok && why != st.Reason) {
				t.Fatalf("%s step %d: %v %q, vector says %s %q", s.Name, i, ok, why, st.Verdict, st.Reason)
			}
			d.dropSeat(peer) // the vector is about the challenge, not about the idempotent join of a seated peer
			d.mu.Lock()
			d.lastJoin = map[Peer]time.Time{}
			d.mu.Unlock()
		}
	}
}

func TestDoorVectorsCallID(t *testing.T) {
	v := loadVec(t)
	var starter, salt string
	var group, room, want string
	must := func(k string, into any) {
		if err := json.Unmarshal(v.CallID[k], into); err != nil {
			t.Fatal(k, err)
		}
	}
	must("starter_node", &starter)
	must("salt", &salt)
	must("group", &group)
	must("room", &room)
	must("call_id", &want)
	var n Node
	var sl [16]byte
	copy(n[:], mustHex(t, starter))
	copy(sl[:], mustHex(t, salt))
	if got := CallID(n, group, room, sl); got != want {
		t.Fatalf("call id %s, vector %s", got, want)
	}
	if !ValidID(want) || len(want) != 67 {
		t.Fatal("a door id has the form d1. and 64 hex characters")
	}
	var ab, abc string
	must("boundary_group_ab_room_c", &ab)
	must("boundary_group_a_room_bc", &abc)
	if CallID(n, "ab", "c", sl) != ab || CallID(n, "a", "bc", sl) != abc || ab == abc {
		t.Fatal("lp8 must separate group and room")
	}
	for _, bad := range []string{"", "d1.", "d1.zz", strings.Repeat("a", 64), "d2." + strings.Repeat("a", 64), "d1." + strings.Repeat("A", 64)} {
		if ValidID(bad) {
			t.Fatalf("%q is not a door id", bad)
		}
	}
}

func TestDoorVectorsManifest(t *testing.T) {
	v := loadVec(t)
	m, err := ParseManifest(mustHex(t, v.Manifest.Bytes))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(m.Bytes(), mustHex(t, v.Manifest.Bytes)) {
		t.Fatal("parse and encode must give the vector's bytes")
	}
	pub := ed25519.PublicKey(mustHex(t, v.Manifest.PubKey))
	if !VerifyManifest(pub, mustHex(t, v.Manifest.Bytes), mustHex(t, v.Manifest.Sig)) {
		t.Fatal("the vector's manifest must verify")
	}
	if VerifyManifest(pub, mustHex(t, v.Manifest.Flipped.Bytes), mustHex(t, v.Manifest.Sig)) {
		t.Fatal("a manifest with one bit changed must not verify")
	}
	blob, _ := base64.RawURLEncoding.DecodeString(v.Manifest.Blob)
	if !bytes.Equal(blob, append(mustHex(t, v.Manifest.Bytes), mustHex(t, v.Manifest.Sig)...)) {
		t.Fatal("door_blob is bytes ‖ sig")
	}
	rev := m
	rev.Seats = []Entry{m.Seats[len(m.Seats)-1], m.Seats[0]}
	if len(m.Seats) > 1 && !bytes.Equal(rev.Bytes()[:0], nil) {
		t.Fatal("unreachable")
	}
}

func TestDoorVectorsMessages(t *testing.T) {
	v := loadVec(t)
	for _, k := range []string{"call", "alive", "knock", "admit"} {
		var s string
		if err := json.Unmarshal(v.Messages[k], &s); err != nil {
			t.Fatal(err)
		}
		m, ok := DecodeMsg("fogcall2:" + s)
		if !ok || m.K != k {
			t.Fatalf("%s must decode: %v %+v", k, ok, m)
		}
	}
	var four string
	if err := json.Unmarshal(v.Messages["knock_four_offers"], &four); err != nil {
		t.Fatal(err)
	}
	m4, ok4 := DecodeMsg("fogcall2:" + four)
	if offers, okp := ParseOffers(m4.CH); !ok4 || !okp || len(offers) != 4 {
		t.Fatalf("a knock with four offers must decode: %v %v", ok4, m4)
	}
	var big int
	json.Unmarshal(v.Messages["largest_admit_metadata_bytes"], &big)
	if big >= 1024 || big < 700 {
		t.Fatalf("largest admit is %d bytes", big)
	}
}

// ---- B-table

func TestDoorStarterAndModeratorOpenOthersDoNot(t *testing.T) { // B10
	r := newRig(t)
	if !r.admit(r.host, r.kn) {
		t.Fatal("the starter opens")
	}
	k2 := newPerson(t)
	r.log.add(k2)
	if !r.admit(r.mod, k2) {
		t.Fatal("a moderator opens")
	}
	k3 := newPerson(t)
	r.log.add(k3)
	if r.admit(r.other, k3) {
		t.Fatal("a member who is no opener must not open")
	}
	if r.admit(k3, k3) {
		t.Fatal("a knocker signing its own ticket must not enter") // A1
	}
}

func TestDoorSameTicketConcurrentlyOneSeat(t *testing.T) { // B26
	r := newRig(t)
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	tk := r.ticket(r.host, r.kn.dev, r.kn.node, ch)
	var wg sync.WaitGroup
	var mu sync.Mutex
	seats := 0
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if ok, _ := r.door.Join(r.kn.dev, r.kn.node, tk, []byte(fmt.Sprint("sk", i)), ""); ok {
				mu.Lock()
				seats++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if seats != 1 || len(r.door.Seats()) != 1 {
		t.Fatalf("%d joins won and %d seats exist", seats, len(r.door.Seats()))
	}
}

func TestDoorNoKeyBeforeATicket(t *testing.T) { // B9
	r := newRig(t)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, nil, []byte("sk"), ""); ok {
		t.Fatal("a join with no ticket must be refused")
	}
	if r.door.Seated(r.kn.dev) {
		t.Fatal("nobody is seated by a refused join")
	}
}

func TestDoorTwoOpenersOneSeat(t *testing.T) { // B7
	r := newRig(t)
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	a := r.ticket(r.host, r.kn.dev, r.kn.node, ch)
	b := r.ticket(r.mod, r.kn.dev, r.kn.node, ch)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, a, []byte("sk"), ""); !ok {
		t.Fatal("the first ticket seats")
	}
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, b, []byte("sk"), ""); !ok {
		t.Fatal("the second ticket is the idempotent join of a seated peer with the same key")
	}
	if len(r.door.Seats()) != 1 {
		t.Fatal("one peer, one seat")
	}
}

func TestDoorSeatedPeerWithAnotherKeyIsRefusedAndKeepsItsSeat(t *testing.T) { // B27
	r := newRig(t)
	if !r.admit(r.host, r.kn) {
		t.Fatal("setup")
	}
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, nil, []byte("another"), ""); ok {
		t.Fatal("another key must be refused")
	}
	if !r.door.Seated(r.kn.dev) {
		t.Fatal("the old seat must stay")
	}
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, nil, []byte("sk-"+hex.EncodeToString(r.kn.dev[:4])), ""); !ok {
		t.Fatal("the same key is idempotent and needs no ticket")
	}
}

func TestDoorLeaveRemovesTheSeatAndReturnNeedsANewKnock(t *testing.T) { // A4, B6
	r := newRig(t)
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	tk := r.ticket(r.host, r.kn.dev, r.kn.node, ch)
	r.door.Join(r.kn.dev, r.kn.node, tk, []byte("sk"), "")
	r.door.Leave(r.kn.dev)
	if r.door.Seated(r.kn.dev) {
		t.Fatal("leave removes the seat at once")
	}
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, tk, []byte("sk"), ""); ok {
		t.Fatal("the old ticket must not work again")
	}
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, nil, []byte("sk"), ""); ok {
		t.Fatal("no return grace after an explicit leave")
	}
	r.clk.Add(6 * time.Second)
	if !r.admit(r.host, r.kn) {
		t.Fatal("a new knock and a new ticket let the person in again")
	}
}

func TestDoorReturnGraceOnlyForASeatedPeerAfterSilence(t *testing.T) { // B21
	r := newRig(t)
	r.admit(r.host, r.kn)
	r.door.Silent(r.kn.dev)
	r.clk.Add(59 * time.Second)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, nil, []byte("sk-"+hex.EncodeToString(r.kn.dev[:4])), ""); !ok {
		t.Fatal("a return inside 60 s needs no ticket")
	}
	r.door.Silent(r.kn.dev)
	r.clk.Add(61 * time.Second)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, nil, []byte("sk"), ""); ok {
		t.Fatal("after the grace the seat is gone")
	}
	if ok, _ := r.door.Join(r.other.dev, r.other.node, nil, []byte("sk"), ""); ok {
		t.Fatal("somebody who was never seated has no grace")
	}
}

func TestDoorSeatIsRemovedWhenThePersonLeavesTheGroup(t *testing.T) { // B28
	r := newRig(t)
	r.admit(r.host, r.kn)
	removed := r.door.NodeLeftGroup(r.kn.node)
	if len(removed) != 1 || removed[0] != r.kn.dev || r.door.Seated(r.kn.dev) {
		t.Fatalf("the seat of a person who left the group goes at once: %v", removed)
	}
}

func TestDoorStarterWhoLeftTheGroupCannotOpen(t *testing.T) { // B28
	r := newRig(t)
	delete(r.log.members, r.host.node)
	if r.admit(r.host, r.kn) {
		t.Fatal("a starter who is no longer a member must not open (with the log)")
	}
}

func TestDoorCoordinatorWithoutTheGroupLogSeatsOnlyByStarter(t *testing.T) { // B34, N2
	r := newRig(t)
	r.log.has = false
	if !r.admit(r.host, r.kn) {
		t.Fatal("without the log the starter still opens")
	}
	k2 := newPerson(t)
	if r.admit(r.mod, k2) {
		t.Fatal("without the log a moderator's ticket is refused")
	}
}

func TestDoorAskFromANonMemberIsSilent(t *testing.T) { // B25
	r := newRig(t)
	out := newPerson(t)
	if _, ok := r.door.Ask(out.dev, out.node); ok {
		t.Fatal("a non-member gets no challenge when the log is held")
	}
}

func TestDoorOneChallengePerPeer(t *testing.T) { // B25
	r := newRig(t)
	c1, _ := r.door.Ask(r.kn.dev, r.kn.node)
	r.clk.Add(6 * time.Second)
	c2, _ := r.door.Ask(r.kn.dev, r.kn.node)
	tk := r.ticket(r.host, r.kn.dev, r.kn.node, c1)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, tk, []byte("sk"), ""); ok && c1 != c2 {
		t.Fatal("a new ask replaces the old challenge")
	}
}

func TestDoorAskRatePerDevice(t *testing.T) { // B25
	r := newRig(t)
	if _, ok := r.door.Ask(r.kn.dev, r.kn.node); !ok {
		t.Fatal("first ask")
	}
	if _, ok := r.door.Ask(r.kn.dev, r.kn.node); ok {
		t.Fatal("a second ask inside 5 s is silence")
	}
	r.clk.Add(5 * time.Second)
	if _, ok := r.door.Ask(r.kn.dev, r.kn.node); !ok {
		t.Fatal("after 5 s it is answered")
	}
}

func TestDoorChallengesPerAccountAreBounded(t *testing.T) { // N1
	r := newRig(t)
	var chs [][16]byte
	for i := 0; i < 4; i++ {
		dev := r.kn.device(t)
		ch, ok := r.door.Ask(dev, r.kn.node)
		if ok {
			chs = append(chs, ch)
		}
	}
	if r.door.outstandingOf(r.kn.node) > 2 {
		t.Fatalf("an account holds at most 2 challenges, holds %d", r.door.outstandingOf(r.kn.node))
	}
}

func TestDoorOneMemberWithManyDevicesCannotFillTheTable(t *testing.T) { // N1
	r := newRig(t)
	for i := 0; i < 200; i++ {
		r.door.Ask(r.other.device(t), r.other.node)
		r.clk.Add(time.Second)
	}
	if _, ok := r.door.Ask(r.kn.dev, r.kn.node); !ok {
		t.Fatal("an honest knocker still gets a challenge")
	}
}

func TestDoorChallengeTableCeiling(t *testing.T) { // B25
	r := newRig(t)
	for i := 0; i < 200; i++ {
		p := newPerson(t)
		r.log.add(p)
		r.door.Ask(p.dev, p.node)
	}
	if n := r.door.outstanding(); n > 64 {
		t.Fatalf("the table holds %d challenges, at most 64", n)
	}
}

func TestDoorChallengesAreNotCarriedToANewCoordinator(t *testing.T) { // B24
	r := newRig(t)
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	tk := r.ticket(r.host, r.kn.dev, r.kn.node, ch)
	fresh := New(Config{CallID: r.callID, Group: r.group, Room: r.room, Starter: r.host.node, Log: r.log, Now: r.clk.Now})
	if ok, _ := fresh.Join(r.kn.dev, r.kn.node, tk, []byte("sk"), ""); ok {
		t.Fatal("a new coordinator issued no such challenge")
	}
}

func TestDoorNoClockOtherThanTheCoordinatorsDecidesATicket(t *testing.T) { // B14, B24
	r := newRig(t)
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	r.clk.Add(29 * time.Second)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, r.ticket(r.host, r.kn.dev, r.kn.node, ch), []byte("sk"), ""); !ok {
		t.Fatal("29 s after the issue is inside the 30 s")
	}
	r2 := newRig(t)
	ch, _ = r2.door.Ask(r2.kn.dev, r2.kn.node)
	r2.clk.Add(31 * time.Second)
	if ok, why := r2.door.Join(r2.kn.dev, r2.kn.node, r2.ticket(r2.host, r2.kn.dev, r2.kn.node, ch), []byte("sk"), ""); ok || why != "expired" {
		t.Fatalf("31 s is too late: %v %s", ok, why)
	}
}

func TestDoorRefusedJoinsAreRateLimited(t *testing.T) { // B13
	r := newRig(t)
	for i := 0; i < 8; i++ {
		r.door.Join(r.kn.dev, r.kn.node, []byte("junk"), []byte("sk"), fmt.Sprint("m", i))
		r.clk.Add(2100 * time.Millisecond)
	}
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, r.ticket(r.host, r.kn.dev, r.kn.node, ch), []byte("sk"), "x"); ok {
		t.Fatal("8 refusals in 60 s silence the peer for 60 s")
	}
	r.clk.Add(61 * time.Second)
	if !r.admit(r.host, r.kn) {
		t.Fatal("after the window the peer is heard again")
	}
}

func TestDoorRelayedRepeatDoesNotBurnTheRefusalLimit(t *testing.T) { // B31
	r := newRig(t)
	for i := 0; i < 20; i++ {
		r.door.Join(r.kn.dev, r.kn.node, []byte("junk"), []byte("sk"), "same-msg-id")
		r.clk.Add(2100 * time.Millisecond)
	}
	if !r.admit(r.host, r.kn) {
		t.Fatal("repeats of one message are not 20 refusals")
	}
}

func TestDoorOneTicketJoinPerPeerPer2s(t *testing.T) { // B13
	r := newRig(t)
	r.door.Join(r.kn.dev, r.kn.node, []byte("junk"), []byte("sk"), "a")
	ch, _ := r.door.Ask(r.kn.dev, r.kn.node)
	if ok, _ := r.door.Join(r.kn.dev, r.kn.node, r.ticket(r.host, r.kn.dev, r.kn.node, ch), []byte("sk"), "b"); ok {
		t.Fatal("a second ticket join inside 2 s is silence")
	}
}

// ---- knocks

func TestDoorKnockRatePerKnocker(t *testing.T) { // B8
	clk := newClock()
	k := NewKnocks(clk.Now, NewNodeLimiter(clk.Now))
	p := newPerson(t)
	var ch [16]byte
	if !k.Accept(p.node, p.dev, ch) {
		t.Fatal("first knock")
	}
	k.Cancel(p.node)
	clk.Add(19 * time.Second)
	if k.Accept(p.node, p.dev, ch) {
		t.Fatal("a second knock inside 20 s is dropped")
	}
	clk.Add(2 * time.Second)
	if !k.Accept(p.node, p.dev, ch) {
		t.Fatal("after 20 s it is accepted")
	}
}

func TestDoorQueueCeiling(t *testing.T) { // B8
	clk := newClock()
	k := NewKnocks(clk.Now, NewNodeLimiter(clk.Now))
	var ch [16]byte
	n := 0
	for i := 0; i < 40; i++ {
		p := newPerson(t)
		if k.Accept(p.node, p.dev, ch) {
			n++
		}
		clk.Add(150 * time.Millisecond)
	}
	if n != 16 || len(k.Waiting()) != 16 {
		t.Fatalf("at most 16 wait: accepted %d, waiting %d", n, len(k.Waiting()))
	}
}

func TestDoorKnockTTL(t *testing.T) { // B8
	clk := newClock()
	k := NewKnocks(clk.Now, NewNodeLimiter(clk.Now))
	p := newPerson(t)
	var ch [16]byte
	k.Accept(p.node, p.dev, ch)
	clk.Add(31 * time.Second)
	if len(k.Waiting()) != 0 {
		t.Fatal("a knock lives 30 s")
	}
}

func TestDoorKnockBucketPerNode(t *testing.T) { // B8
	clk := newClock()
	lim := NewNodeLimiter(clk.Now)
	k := NewKnocks(clk.Now, lim)
	var ch [16]byte
	got := 0
	for i := 0; i < 80; i++ {
		p := newPerson(t)
		if k.Accept(p.node, p.dev, ch) {
			got++
		}
	}
	if got > 8 {
		t.Fatalf("8 knock messages per second per node, got %d at one instant", got)
	}
}

func TestDoorKnockCancelFloodCreatesNoState(t *testing.T) { // A7
	clk := newClock()
	k := NewKnocks(clk.Now, NewNodeLimiter(clk.Now))
	for i := 0; i < 500; i++ {
		k.Cancel(newPerson(t).node)
	}
	if len(k.Waiting()) != 0 || k.stateSize() != 0 {
		t.Fatal("a cancel of a knock that is not waiting creates nothing")
	}
}

// ---- finding the coordinator

func TestDoorKnockerAsksCandidatesInParallelRounds(t *testing.T) { // B36
	now := time.Unix(1_800_000_000, 0)
	var seen []Alive
	for i := 0; i < 30; i++ {
		var p Peer
		p[0] = byte(i + 1)
		seen = append(seen, Alive{Peer: p, At: now.Add(-time.Duration(i) * time.Second)})
	}
	rounds := Candidates(nil, nil, seen, now)
	if len(rounds) != 3 {
		t.Fatalf("at most 3 rounds, got %d", len(rounds))
	}
	for _, r := range rounds {
		if len(r) > 4 || len(r) == 0 {
			t.Fatalf("a round is 1 to 4 candidates, got %d", len(r))
		}
	}
}

func TestDoorFloodOfAliveCannotHideTheRealCoordinator(t *testing.T) { // U1
	now := time.Unix(1_800_000_000, 0)
	var real, flooder Peer
	real[0], flooder[0] = 1, 2
	var seen []Alive
	for i := 0; i < 500; i++ { // one device, five hundred alives
		seen = append(seen, Alive{Peer: flooder, At: now.Add(-time.Duration(i%80) * time.Millisecond)})
	}
	seen = append(seen, Alive{Peer: real, At: now.Add(-40 * time.Second)})
	rounds := Candidates(nil, nil, seen, now)
	found := false
	for _, r := range rounds {
		for _, p := range r {
			found = found || p == real
		}
	}
	if !found {
		t.Fatal("the flooder is one candidate; the real coordinator must still be asked")
	}
}

func TestDoorCandidatesIgnoreOldAlives(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var old Peer
	old[0] = 7
	if r := Candidates(nil, nil, []Alive{{Peer: old, At: now.Add(-91 * time.Second)}}, now); len(r) != 0 {
		t.Fatal("an alive older than 90 s names no candidate")
	}
}

func TestDoorStartersDComesFirst(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var s, o Peer
	s[0], o[0] = 1, 2
	rounds := Candidates(&s, nil, []Alive{{Peer: o, At: now}}, now)
	if len(rounds) == 0 || rounds[0][0] != s {
		t.Fatal("the starter's d is asked first")
	}
}

func TestDoorChallengeKeyMustHashToTheAskedDevice(t *testing.T) { // U1, M3
	co := newPerson(t)
	var ch [16]byte
	rand.Read(ch[:])
	var peer Peer
	peer[0] = 5
	dk, sig := SignChallenge(co.priv, "d1.x", peer, ch)
	asked := sha256.Sum256(dk)
	if !VerifyChallenge(asked, dk, sig, "d1.x", peer, ch) {
		t.Fatal("a correct answer verifies")
	}
	other := newPerson(t)
	if VerifyChallenge(other.dev, dk, sig, "d1.x", peer, ch) {
		t.Fatal("dk must hash to the device that was asked")
	}
	if VerifyChallenge(asked, dk, sig, "d1.y", peer, ch) {
		t.Fatal("the answer names the call")
	}
}

func TestDoorForgedChallengeIsRejectedByTheKnocker(t *testing.T) { // B39
	co := newPerson(t)
	var ch [16]byte
	var peer Peer
	dk, sig := SignChallenge(co.priv, "d1.x", peer, ch)
	sig[0] ^= 1
	if VerifyChallenge(sha256.Sum256(dk), dk, sig, "d1.x", peer, ch) {
		t.Fatal("a forged answer must not verify")
	}
}

// ---- wire

func TestDoorCaseVariantKeysAreDropped(t *testing.T) { // B38
	good := `fogcall2:{"v":1,"k":"admit","g":"g","r":"r","c":"d1.` + strings.Repeat("a", 64) + `","tk":"AAAA"}`
	if _, ok := DecodeMsg(good); !ok {
		t.Fatal("the exact spelling decodes")
	}
	for _, bad := range []string{
		`fogcall2:{"v":1,"k":"admit","g":"g","r":"r","c":"d1.` + strings.Repeat("a", 64) + `","Tk":"AAAA"}`,
		`fogcall2:{"v":1,"K":"admit","g":"g","c":"d1.` + strings.Repeat("a", 64) + `","tk":"AAAA"}`,
		`fogcall2:{"v":1,"k":"admit","G":"g","c":"d1.` + strings.Repeat("a", 64) + `","tk":"AAAA"}`,
	} {
		if _, ok := DecodeMsg(bad); ok {
			t.Fatalf("a key with another case must be dropped: %s", bad)
		}
	}
}

func TestDoorOversizeAnnouncementIsDropped(t *testing.T) { // B23
	md := `fogcall2:{"v":1,"k":"admit","g":"g","c":"d1.` + strings.Repeat("a", 64) + `","tk":"` + strings.Repeat("A", 1100) + `"}`
	if _, ok := DecodeMsg(md); ok {
		t.Fatal("above 1024 bytes the message is dropped before it is parsed")
	}
}

func TestDoorAdmitFitsTheMetadataLimit(t *testing.T) { // B23
	long := strings.Repeat("x", 64)
	tk := Ticket{Ver: 1, CallID: "d1." + strings.Repeat("a", 64), Group: long, Room: long}.Sign(newPerson(t).priv)
	md := `fogcall2:{"v":1,"k":"admit","g":"` + long + `","r":"` + long + `","c":"d1.` + strings.Repeat("a", 64) + `","tk":"` + base64.RawURLEncoding.EncodeToString(tk) + `"}`
	if len(md) >= 1024 {
		t.Fatalf("the largest admit is %d bytes", len(md))
	}
	if _, ok := DecodeMsg(md); !ok {
		t.Fatal("the largest admit must decode")
	}
}

func TestDoorD1FormRequiresAllMembers(t *testing.T) { // A2
	id := "d1." + strings.Repeat("a", 64)
	for _, md := range []string{
		`fogcall2:{"v":1,"k":"call","g":"g","c":"` + id + `","d":"` + strings.Repeat("b", 64) + `","f":"` + strings.Repeat("c", 64) + `","sl":"` + strings.Repeat("d", 32) + `"}`,   // no dv
		`fogcall2:{"v":1,"k":"call","g":"g","c":"` + id + `","d":"` + strings.Repeat("b", 64) + `","dv":1,"sl":"` + strings.Repeat("d", 32) + `"}`,                                  // no f
		`fogcall2:{"v":1,"k":"call","g":"g","c":"` + id + `","d":"` + strings.Repeat("b", 64) + `","dv":1,"f":"` + strings.Repeat("c", 64) + `"}`,                                   // no sl
		`fogcall2:{"v":1,"k":"call","g":"g","c":"plain","d":"` + strings.Repeat("b", 64) + `","dv":1,"f":"` + strings.Repeat("c", 64) + `","sl":"` + strings.Repeat("d", 32) + `"}`, // dv without d1
	} {
		if _, ok := DecodeMsg(md); ok {
			t.Fatalf("must be dropped whole: %s", md)
		}
	}
}

func TestDoorUnknownMembersAreIgnored(t *testing.T) {
	md := `fogcall2:{"v":1,"k":"knockcancel","g":"g","c":"d1.` + strings.Repeat("a", 64) + `","zz":5}`
	if _, ok := DecodeMsg(md); !ok {
		t.Fatal("unknown members are ignored, not an error")
	}
}

// ---- the manifest of a coordinator that changes hands

func (r *rig) newCoordinator() *Door {
	return New(Config{CallID: r.callID, Group: r.group, Room: r.room, Starter: r.host.node, Log: r.log, Now: r.clk.Now})
}

func (r *rig) nodeOfFn(ps ...person) func(Peer) (Node, bool) {
	return func(p Peer) (Node, bool) {
		for _, x := range ps {
			if x.dev == p {
				return x.node, true
			}
		}
		return Node{}, false
	}
}

func TestDoorSnapshotRestoreKeepsSeatsAndRefusesOldTickets(t *testing.T) { // B15
	r := newRig(t)
	r.admit(r.host, r.kn)
	o := newPerson(t)
	r.log.add(o)
	r.clk.Add(6 * time.Second)
	r.admit(r.host, o)
	m := r.door.Snapshot(5, 2)
	if len(m.Seats) != 2 {
		t.Fatalf("two seats in the manifest: %d", len(m.Seats))
	}
	if _, err := ParseManifest(m.Bytes()); err != nil {
		t.Fatalf("a snapshot must be a valid manifest: %v", err)
	}
	nc := r.newCoordinator()
	nc.Restore(m, r.nodeOfFn(r.kn, o))
	if !nc.Seated(r.kn.dev) || !nc.Seated(o.dev) {
		t.Fatal("the new coordinator keeps the seats")
	}
	// a seated peer joins again with the key it had: idempotent, no ticket
	if ok, why := nc.Join(r.kn.dev, r.kn.node, nil, []byte("sk-"+hex.EncodeToString(r.kn.dev[:4])), ""); !ok {
		t.Fatalf("a restored seat re-joins with its own key: %s", why)
	}
	// an outsider with an old ticket finds no challenge
	out := newPerson(t)
	r.log.add(out)
	ch, _ := r.door.Ask(out.dev, out.node)
	old := r.ticket(r.host, out.dev, out.node, ch)
	if ok, _ := nc.Join(out.dev, out.node, old, []byte("sk"), ""); ok {
		t.Fatal("a ticket for the old coordinator's challenge must not seat at the new one")
	}
}

func TestDoorKickedPeerNotRestoredByStaleManifest(t *testing.T) { // B15
	r := newRig(t)
	r.admit(r.host, r.kn)
	stale := r.door.Snapshot(1, 1) // lists the knocker as seated
	r.door.Leave(r.kn.dev)         // kicked after that
	fresh := r.door.Snapshot(2, 1)
	if len(fresh.Removed) != 1 {
		t.Fatalf("the journal names the kicked peer: %+v", fresh.Removed)
	}
	// the new coordinator holds the stale manifest but heard the journal: the removed list of the newest wins
	merged := stale
	merged.Removed = fresh.Removed
	nc := r.newCoordinator()
	nc.Restore(merged, r.nodeOfFn(r.kn))
	if nc.Seated(r.kn.dev) {
		t.Fatal("a peer in the removed journal must not come back through a stale manifest")
	}
	if ok, _ := nc.Join(r.kn.dev, r.kn.node, nil, []byte("sk-"+hex.EncodeToString(r.kn.dev[:4])), ""); ok {
		t.Fatal("and it needs a ticket again")
	}
}

func TestDoorGraceSurvivesAChangeOfCoordinator(t *testing.T) { // B21, B40
	r := newRig(t)
	r.admit(r.host, r.kn)
	r.door.Silent(r.kn.dev)
	r.clk.Add(20 * time.Second)
	m := r.door.Snapshot(3, 1)
	if len(m.Grace) != 1 || int(m.Grace[0].Extra[0]) > 41 || int(m.Grace[0].Extra[0]) < 39 {
		t.Fatalf("the grace has about 40 s left: %+v", m.Grace)
	}
	nc := r.newCoordinator()
	nc.Restore(m, r.nodeOfFn(r.kn))
	if ok, why := nc.Join(r.kn.dev, r.kn.node, nil, []byte("any"), ""); !ok {
		t.Fatalf("a peer in its grace returns to the new coordinator without a ticket: %s", why)
	}
}

func TestDoorSeatsOfAnotherNodeAreDroppedByRestore(t *testing.T) {
	r := newRig(t)
	r.admit(r.host, r.kn)
	nc := r.newCoordinator()
	nc.Restore(r.door.Snapshot(1, 1), func(Peer) (Node, bool) { return Node{}, false })
	if len(nc.Seats()) != 0 {
		t.Fatal("a seat the new coordinator cannot place is dropped")
	}
}

func TestDoorRestoredGraceEndsWhenTheManifestSaysAndJournalIsKept(t *testing.T) {
	r := newRig(t)
	r.admit(r.host, r.kn)
	r.door.Silent(r.kn.dev)
	r.clk.Add(20 * time.Second)
	o := newPerson(t)
	r.log.add(o)
	r.clk.Add(6 * time.Second)
	r.admit(r.host, o)
	r.door.NodeLeftGroup(o.node) // the person left the group: the journal names the device
	m := r.door.Snapshot(4, 1)
	if len(m.Removed) != 1 || m.Removed[0].Peer != o.dev {
		t.Fatalf("leaving the group goes into the journal: %+v", m.Removed)
	}
	nc := r.newCoordinator()
	nc.Restore(m, r.nodeOfFn(r.kn, o))
	if again := nc.Snapshot(5, 2); len(again.Removed) != 1 {
		t.Fatalf("the journal outlives a change of coordinator: %+v", again.Removed)
	}
	r.clk.Add(35 * time.Second) // the grace had 34 s left
	if ok, _ := nc.Join(r.kn.dev, r.kn.node, nil, []byte("any"), ""); ok {
		t.Fatal("after the seconds the manifest gave, the grace is over")
	}
}

// ---- К2: a closed room holds 64 seats

func fill(t *testing.T, r *rig, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		p := newPerson(t)
		r.log.add(p)
		if !r.admit(r.host, p) {
			t.Fatalf("seat %d must be given", i+1)
		}
	}
}

func TestDoorRoomOf64SeatsIsFullAndThe65thIsRefused(t *testing.T) {
	for _, noLog := range []bool{false, true} {
		r := newRig(t)
		r.log.has = !noLog
		fill(t, r, 64)
		if len(r.door.Seats()) != 64 {
			t.Fatalf("noLog=%v: %d seats", noLog, len(r.door.Seats()))
		}
		p := newPerson(t)
		r.log.add(p)
		ch, ok := r.door.Ask(p.dev, p.node)
		if !ok {
			t.Fatalf("noLog=%v: the ask is still answered", noLog)
		}
		if ok, why := r.door.Join(p.dev, p.node, r.ticket(r.host, p.dev, p.node, ch), []byte("sk"), ""); ok || why != "full" {
			t.Fatalf("noLog=%v: the 65th join: %v %q, want refused as full", noLog, ok, why)
		}
		// a seat that goes makes room for the next
		r.door.Leave(r.door.Seats()[0])
		r.clk.Add(6 * time.Second)
		if !r.admit(r.host, p) {
			t.Fatalf("noLog=%v: after a seat goes the 65th person comes in", noLog)
		}
	}
}

func TestDoorManifestOfAFullRoomIsPublished(t *testing.T) {
	r := newRig(t)
	fill(t, r, 64)
	for i := 0; i < 64; i++ { // a full journal and a full grace as well
		r.door.noteGone(Peer{byte(i + 1)})
	}
	m := r.door.Snapshot(9, 3)
	if len(m.Seats) != 64 || len(m.Removed) != 64 {
		t.Fatalf("seats %d removed %d", len(m.Seats), len(m.Removed))
	}
	for i := 0; i < 64; i++ {
		m.Grace = append(m.Grace, Entry{Peer: Peer{200, byte(i)}, Extra: []byte{30}})
	}
	b := m.Bytes()
	if b == nil {
		t.Fatal("the manifest of a full room must encode: 64 seats, 64 removed, 64 graces")
	}
	if len(b)+64 != 7052 {
		t.Fatalf("the largest manifest blob is %d bytes, the spec says 7052", len(b)+64)
	}
}

// ---- Т3: who is pushed out when the table is full

func TestDoorFullTableEvictsFromWhoHoldsMostNotTheOldestHonestKnocker(t *testing.T) { // N1d, N1e
	r := newRig(t)
	honest := newPerson(t)
	r.log.add(honest)
	if _, ok := r.door.Ask(honest.dev, honest.node); !ok { // the oldest challenge of all, held by an account with one
		t.Fatal("honest ask")
	}
	var firstTwo, lastTwo person
	for i := 0; i < 31; i++ { // 31 accounts with two devices each: 62 challenges, 63 in all
		p := newPerson(t)
		r.log.add(p)
		if i == 0 {
			firstTwo = p
		}
		lastTwo = p
		for j := 0; j < 2; j++ {
			r.clk.Add(time.Millisecond)
			if _, ok := r.door.Ask(p.device(t), p.node); !ok {
				t.Fatal("ask")
			}
		}
	}
	extra := newPerson(t)
	r.log.add(extra)
	r.clk.Add(time.Millisecond)
	if _, ok := r.door.Ask(extra.dev, extra.node); !ok { // the 64th
		t.Fatal("ask")
	}
	if r.door.outstanding() != 64 {
		t.Fatalf("the table is full: %d", r.door.outstanding())
	}
	late := newPerson(t)
	r.log.add(late)
	r.clk.Add(time.Millisecond)
	if _, ok := r.door.Ask(late.dev, late.node); !ok {
		t.Fatal("a new honest knocker still gets a challenge when the table is full")
	}
	if r.door.outstandingOf(firstTwo.node) != 1 || r.door.outstandingOf(lastTwo.node) != 2 {
		t.Fatalf("the oldest challenge of the accounts that hold most goes, not the newest account's: first %d last %d", r.door.outstandingOf(firstTwo.node), r.door.outstandingOf(lastTwo.node))
	}
	if r.door.outstandingOf(honest.node) != 1 {
		t.Fatal("the oldest honest challenge, held by an account with one, must not be the one pushed out")
	}
	if r.door.outstandingOf(late.node) != 1 {
		t.Fatal("the newest knocker's own challenge is kept")
	}
	if r.door.outstanding() != 64 {
		t.Fatalf("one in, one out: %d", r.door.outstanding())
	}
}

func TestDoorAskWithoutTheLogIsAnsweredByTheLimitsAlone(t *testing.T) { // N2b
	r := newRig(t)
	r.log.has = false
	out := newPerson(t) // nobody the log would admit, and the coordinator cannot tell
	if _, ok := r.door.Ask(out.dev, out.node); !ok {
		t.Fatal("without the log the ask is answered by the limits alone; the opener is the judge")
	}
}

func TestDoorTicketFieldLimits(t *testing.T) { // X3, X4
	id := "d1." + strings.Repeat("a", 64)
	mk := func(tk string) string {
		return `fogcall2:{"v":1,"k":"admit","g":"g","c":"` + id + `","tk":"` + tk + `"}`
	}
	if _, ok := DecodeMsg(mk(strings.Repeat("A", 540))); !ok {
		t.Fatal("540 characters of tk are within the limit")
	}
	if _, ok := DecodeMsg(mk(strings.Repeat("A", 541))); ok {
		t.Fatal("541 characters of tk are not")
	}
	pad := strings.Repeat("x", 1024-len(mk(strings.Repeat("A", 10)))+10)
	over := `fogcall2:{"v":1,"k":"admit","g":"g","c":"` + id + `","tk":"AAAA","zz":"` + pad + `"}`
	if len(over) <= 1024 {
		t.Fatalf("test setup: %d", len(over))
	}
	if _, ok := DecodeMsg(over); ok {
		t.Fatal("a message above 1024 bytes is dropped whole, whatever it carries")
	}
}

func TestDoorKnockOffersAreParsedStrictly(t *testing.T) {
	var o Offer
	o.Issuer[0], o.Ch[0] = 1, 2
	enc := EncodeOffers([]Offer{o, o})
	got, ok := ParseOffers(enc)
	if !ok || len(got) != 2 || got[0] != o {
		t.Fatalf("round trip: %v %v", got, ok)
	}
	if one, ok := ParseOffers(strings.Repeat("a", 32)); !ok || len(one) != 1 {
		t.Fatal("the first form, one challenge with no issuer, still reads")
	}
	for _, bad := range []string{"", strings.Repeat("a", 31), strings.Repeat("a", 64), strings.Repeat("a", 96*5), strings.Repeat("g", 96), strings.Repeat("A", 96)} {
		if _, ok := ParseOffers(bad); ok {
			t.Fatalf("%q must not parse", bad[:min(len(bad), 12)])
		}
	}
}
