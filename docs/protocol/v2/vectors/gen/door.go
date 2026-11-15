package main

// Vectors of the door of a voice room (door.json): the bound call id, the door ticket, the door
// manifest and the announcements of services.md §9.4. Written from the specification, not from the
// Go code: the implementation's test checks these bytes. Added alongside the other files; nothing
// that exists changes.
//
// The signature domains are constants of this file and of the specification; a typo in one of them is
// caught by the implementation's test, not here.

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"
)

const (
	doorTicketDomain   = "echofog/call2/door-ticket"
	doorManifestDomain = "echofog/call2/door-manifest"
	doorIDDomain       = "echofog/call2/door-id"
	doorIDPrefix       = "d1."
	doorTicketMagic    = "EFDT"
	doorManifestMagic  = "EFDM"
	doorVer            = 1
	doorChallengeLife  = 30  // seconds, by the coordinator's own clock
	doorMaxField       = 64  // bytes of group and room
	doorMaxCallID      = 67  // "d1." and 64 hex characters
	doorMaxTicket      = 400 // bytes of the whole ticket
	doorMaxList        = 64  // seats, removed and grace entries of a manifest
)

// doorSeeds logs every seed the file uses, as the other vector files do.
var doorSeeds = &seedLog{}

func doorSeed(name string) []byte { return doorSeeds.get("door " + name) }

func lp8(b []byte) []byte {
	if len(b) > doorMaxCallID {
		panic("door field too long")
	}
	return append([]byte{byte(len(b))}, b...)
}

// doorCallID is the id of a call with a door: a distinguishable form that commits to the starter,
// the group, the room and a salt, so only the starter can announce a call under it (§9.4.3).
func doorCallID(host []byte, group, room string, salt []byte) string {
	h := sha([]byte(doorIDDomain), host, lp8([]byte(group)), lp8([]byte(room)), salt)
	return doorIDPrefix + hex.EncodeToString(h)
}

// ---------------------------------------------------------------------------------------------
// The ticket

type doorTicket struct {
	ver                 byte
	callID, group, room string
	peer, knockerNode   []byte
	openerAkey          []byte
	challenge           []byte
}

func (t doorTicket) body() []byte {
	return cat([]byte(doorTicketMagic), []byte{t.ver}, lp8([]byte(t.callID)), lp8([]byte(t.group)), lp8([]byte(t.room)),
		t.peer, t.knockerNode, t.openerAkey, t.challenge)
}

func (t doorTicket) sign(opener signer) []byte {
	body := t.body()
	return cat(body, ed25519.Sign(opener.priv, cat([]byte(doorTicketDomain), body)))
}

// doorContext is what the coordinator knows when a join with a ticket arrives.
type doorContext struct {
	callID, group, room string
	joinPeer, joinNode  []byte
	host                []byte   // node id of the starter, from the bound call id
	admins              [][]byte // node ids of the members that hold Manage in the group
	members             [][]byte // node ids of the members of the group that may speak in the room
	// outstanding are the challenges the coordinator issued and has not taken back: peer, challenge,
	// age in seconds on the coordinator's own clock.
	outstanding []doorChallenge
	// noLog: the coordinator holds no copy of the group log: steps 6 and the membership part of 7 are
	// skipped, and only the starter's ticket is taken (§9.4.5).
	noLog bool
}

type doorChallenge struct {
	peer, ch []byte
	age      int
}

// doorVerify is the reference verification of §9.4.5. The coordinator's clock is the only clock:
// the ticket has no time in it. It returns "" for accept, or the first reason for refusal (the reason
// is for tests; on the wire every refusal is silence).
func doorVerify(raw []byte, c *doorContext) string {
	if len(raw) > doorMaxTicket {
		return "length"
	}
	p := raw
	take := func(n int) []byte {
		if len(p) < n {
			return nil
		}
		b := p[:n]
		p = p[n:]
		return b
	}
	takeLP := func() ([]byte, bool) {
		l := take(1)
		if l == nil || int(l[0]) > doorMaxCallID {
			return nil, false
		}
		if l[0] == 0 {
			return []byte{}, true
		}
		b := take(int(l[0]))
		return b, b != nil
	}
	if !bytes.Equal(take(4), []byte(doorTicketMagic)) {
		return "magic"
	}
	ver := take(1)
	if ver == nil || ver[0] != doorVer {
		return "version"
	}
	callID, ok1 := takeLP()
	group, ok2 := takeLP()
	room, ok3 := takeLP()
	if !ok1 || !ok2 || !ok3 {
		return "malformed"
	}
	peer, node, akey, ch := take(32), take(32), take(33), take(16)
	if peer == nil || node == nil || akey == nil || ch == nil {
		return "malformed"
	}
	body := raw[:len(raw)-len(p)]
	sig := p
	if len(sig) != 64 {
		return "malformed"
	}
	switch {
	case string(callID) != c.callID || string(group) != c.group || string(room) != c.room:
		return "other call"
	case !bytes.Equal(peer, c.joinPeer) || !bytes.Equal(node, c.joinNode):
		return "other knocker"
	}
	// the challenge is taken (and gone) whether or not the rest holds
	found := -1
	for i, o := range c.outstanding {
		if bytes.Equal(o.peer, peer) && bytes.Equal(o.ch, ch) {
			found = i
		}
	}
	if found < 0 {
		return "no such challenge"
	}
	age := c.outstanding[found].age
	c.outstanding = append(c.outstanding[:found:found], c.outstanding[found+1:]...)
	if age > doorChallengeLife {
		return "expired"
	}
	if !c.noLog && !memberOf(c.members, node) {
		return "knocker is not a member"
	}
	opener := sha(akey)
	okSigner := bytes.Equal(opener, c.host) && (c.noLog || memberOf(c.members, opener))
	if !c.noLog {
		for _, a := range c.admins {
			okSigner = okSigner || bytes.Equal(opener, a)
		}
	}
	if !okSigner {
		return "signer"
	}
	if akey[0] != 0x01 || !ed25519.Verify(ed25519.PublicKey(akey[1:]), cat([]byte(doorTicketDomain), body), sig) {
		return "signature"
	}
	return ""
}

func memberOf(set [][]byte, id []byte) bool {
	for _, m := range set {
		if bytes.Equal(m, id) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------------------------
// The manifest of a call with a door

type doorEntry struct {
	peer  []byte
	extra []byte // sk_fp(8) for a seat, age(u16) for a removed peer, left(u8) for a grace entry
}

type doorManifest struct {
	callID                string
	starter, salt         []byte
	seq, epoch            uint64
	seats, removed, grace []doorEntry
}

func sortedEntries(e []doorEntry) []doorEntry {
	out := append([]doorEntry(nil), e...)
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].peer, out[j].peer) < 0 })
	return out
}

func (m doorManifest) bytes() []byte {
	b := cat([]byte(doorManifestMagic), []byte{doorVer}, lp8([]byte(m.callID)), m.starter, m.salt, u64(m.seq), u64(m.epoch))
	for _, list := range [][]doorEntry{m.seats, m.removed, m.grace} {
		if len(list) > doorMaxList {
			panic("door manifest list too long")
		}
		b = append(b, byte(len(list)))
		for _, e := range sortedEntries(list) {
			b = cat(b, e.peer, e.extra)
		}
	}
	return b
}

func (m doorManifest) sign(coordinator signer) []byte {
	b := m.bytes()
	return ed25519.Sign(coordinator.priv, cat([]byte(doorManifestDomain), b))
}

// ---------------------------------------------------------------------------------------------

func genDoor() any {
	doorSeeds = &seedLog{}
	use := func(name string) signer { return newSigner(doorSeed(name)) }
	host, admin, outsider, knocker, coordinator := use("host"), use("admin"), use("outsider"), use("knocker"), use("coordinator")
	salt := doorSeed("call salt")[:16]
	group, room := "g-7f3a", "voice-1"
	callID := doorCallID(host.nodeID(), group, room, salt)
	peer := doorSeed("knocker device")
	ch := doorSeed("challenge 1")[:16]
	otherCh := doorSeed("challenge 2")[:16]

	good := doorTicket{ver: doorVer, callID: callID, group: group, room: room, peer: peer, knockerNode: knocker.nodeID(),
		openerAkey: host.akey(), challenge: ch}
	base := doorContext{callID: callID, group: group, room: room, joinPeer: peer, joinNode: knocker.nodeID(),
		host: host.nodeID(), admins: [][]byte{admin.nodeID()},
		members:     [][]byte{host.nodeID(), admin.nodeID(), knocker.nodeID(), outsider.nodeID()},
		outstanding: []doorChallenge{{peer: peer, ch: ch, age: 10}}}
	clone := func(c doorContext, f func(*doorContext)) doorContext {
		c.outstanding = append([]doorChallenge(nil), c.outstanding...)
		f(&c)
		return c
	}

	type vcase struct {
		name, desc string
		raw        []byte
		ctx        doorContext
		want       string
	}
	var cases []vcase
	add := func(name, desc string, raw []byte, c doorContext, want string) {
		probe := clone(c, func(*doorContext) {})
		got := doorVerify(raw, &probe)
		check(got == want, "door vector "+name+": reference verdict "+got+", wanted "+want)
		cases = append(cases, vcase{name, desc, raw, c, want})
	}
	with := func(f func(*doorTicket)) doorTicket { t := good; f(&t); return t }
	age := func(n int) doorContext {
		return clone(base, func(c *doorContext) { c.outstanding[0].age = n })
	}

	add("host-opens", "the starter opens the door; the challenge is 10 s old", good.sign(host), base, "")
	add("admin-opens", "a moderator opens it",
		with(func(t *doorTicket) { t.openerAkey = admin.akey() }).sign(admin), base, "")
	add("challenge-fresh", "the challenge is 0 s old", good.sign(host), age(0), "")
	add("challenge-at-the-limit", "the challenge is exactly 30 s old: still taken", good.sign(host), age(30), "")
	add("challenge-expired", "the challenge is 31 s old", good.sign(host), age(31), "expired")
	add("no-challenge", "the coordinator issued nothing to this peer (or lost it with a restart or a change of coordinator)",
		good.sign(host), clone(base, func(c *doorContext) { c.outstanding = nil }), "no such challenge")
	add("challenge-of-another-peer", "the challenge was issued to another peer",
		good.sign(host), clone(base, func(c *doorContext) { c.outstanding[0].peer = doorSeed("other device") }), "no such challenge")
	add("another-challenge", "the ticket carries a challenge the coordinator did not issue",
		with(func(t *doorTicket) { t.challenge = otherCh }).sign(host), base, "no such challenge")
	add("used-challenge", "the challenge was taken by an earlier join (it is no longer outstanding): a replay",
		good.sign(host), clone(base, func(c *doorContext) { c.outstanding = nil }), "no such challenge")
	add("for-another-device", "the join comes from another device than the ticket names",
		good.sign(host), clone(base, func(c *doorContext) { c.joinPeer = doorSeed("other device") }), "other knocker")
	add("for-another-account", "the device is right, the account behind it is not",
		good.sign(host), clone(base, func(c *doorContext) { c.joinNode = outsider.nodeID() }), "other knocker")
	add("another-call", "the coordinator's call has another id",
		good.sign(host), clone(base, func(c *doorContext) { c.callID = doorCallID(host.nodeID(), group, room, doorSeed("other salt")[:16]) }), "other call")
	add("another-group", "the same call id and room, another group",
		with(func(t *doorTicket) { t.group = "g-0001" }).sign(host), base, "other call")
	add("another-room", "the same group's other room",
		with(func(t *doorTicket) { t.room = "voice-2" }).sign(host), base, "other call")
	add("no-log-starter-opens", "the coordinator holds no copy of the group log: the starter's ticket is taken",
		good.sign(host), clone(base, func(c *doorContext) { c.noLog = true }), "")
	add("no-log-moderator-refused", "the coordinator holds no copy of the group log: a moderator's ticket is refused",
		with(func(t *doorTicket) { t.openerAkey = admin.akey() }).sign(admin), clone(base, func(c *doorContext) { c.noLog = true }), "signer")
	add("signer-is-no-one", "a valid signature of somebody who is neither the starter nor a moderator",
		with(func(t *doorTicket) { t.openerAkey = outsider.akey() }).sign(outsider), base, "signer")
	add("self-signed-by-the-knocker", "the knocker signs its own ticket",
		with(func(t *doorTicket) { t.openerAkey = knocker.akey() }).sign(knocker), base, "signer")
	add("moderator-no-longer-listed", "a ticket of a moderator whom the coordinator's group log no longer lists",
		with(func(t *doorTicket) { t.openerAkey = admin.akey() }).sign(admin), clone(base, func(c *doorContext) { c.admins = nil }), "signer")
	add("starter-left-the-group", "the starter signs, but the coordinator's group log no longer has it as a member",
		good.sign(host), clone(base, func(c *doorContext) { c.members = [][]byte{admin.nodeID(), knocker.nodeID()} }), "signer")
	add("knocker-not-a-member", "the knocker is no longer a member that may speak in the room",
		good.sign(host), clone(base, func(c *doorContext) { c.members = [][]byte{host.nodeID(), admin.nodeID()} }), "knocker is not a member")
	add("starter-named-but-not-signing", "the ticket names the starter's key and carries the outsider's signature",
		good.sign(outsider), base, "signature")
	signedOther := with(func(t *doorTicket) { t.challenge = otherCh }).sign(host)
	copy(signedOther[len(signedOther)-64-16:len(signedOther)-64], ch)
	add("signed-another-challenge", "the signature covers another challenge than the ticket now carries (reaches the last step)",
		signedOther, base, "signature")
	flipped := good.sign(host)
	flipped[len(flipped)-1] ^= 1
	add("flipped-signature", "one bit of the signature changed", flipped, base, "signature")
	badType := with(func(t *doorTicket) { a := append([]byte(nil), host.akey()...); a[0] = 2; t.openerAkey = a }).sign(host)
	add("akey-of-another-type", "the opener's key carries a type byte other than 1", badType, base, "signer")
	add("unknown-version", "version 2 is not read", with(func(t *doorTicket) { t.ver = 2 }).sign(host), base, "version")
	add("truncated", "the last byte missing", good.sign(host)[:len(good.sign(host))-1], base, "malformed")
	add("trailing-byte", "a byte after the signature", append(good.sign(host), 0), base, "malformed")
	add("too-long", "more than 400 bytes", append(good.sign(host), make([]byte, 400)...), base, "length")

	// lp8 is unambiguous: the pair (group "ab", room "c") and the pair (group "a", room "bc") have
	// different bytes, and a ticket for one is no ticket for the other.
	ambA := doorCallID(host.nodeID(), "ab", "c", salt)
	ambB := doorCallID(host.nodeID(), "a", "bc", salt)
	check(ambA != ambB, "lp8 separates group and room")
	ambTicket := with(func(t *doorTicket) { t.callID, t.group, t.room = ambA, "ab", "c" }).sign(host)
	add("group-room-boundary", "a ticket for group \"ab\" room \"c\" presented where the call is group \"a\" room \"bc\"",
		ambTicket, clone(base, func(c *doorContext) { c.callID, c.group, c.room = ambB, "a", "bc" }), "other call")

	out := []any{}
	hexList := func(l [][]byte) []any {
		o := []any{}
		for _, a := range l {
			o = append(o, hx(a))
		}
		return o
	}
	for _, c := range cases {
		out2 := []any{}
		for _, o := range c.ctx.outstanding {
			out2 = append(out2, O{{"peer", hx(o.peer)}, {"challenge", hx(o.ch)}, {"age_s", o.age}})
		}
		verdict := "accept"
		if c.want != "" {
			verdict = "refuse"
		}
		out = append(out, O{
			{"name", c.name}, {"description", c.desc}, {"ticket", hx(c.raw)},
			{"context", O{{"call_id", c.ctx.callID}, {"group", c.ctx.group}, {"room", c.ctx.room},
				{"join_peer", hx(c.ctx.joinPeer)}, {"join_node", hx(c.ctx.joinNode)}, {"host_node", hx(c.ctx.host)},
				{"moderator_nodes", hexList(c.ctx.admins)}, {"member_nodes", hexList(c.ctx.members)},
				{"has_group_log", !c.ctx.noLog}, {"outstanding_challenges", out2}}},
			{"verdict", verdict}, {"reason_for_tests", c.want},
		})
	}

	// the bound call id: only the starter's announcement may carry it
	other := doorCallID(outsider.nodeID(), group, room, salt)
	check(other != callID, "the id commits to the starter")
	ids := O{
		{"domain", doorIDDomain}, {"form", "\"d1.\" ‖ hex(SHA-256(domain ‖ starter_node(32) ‖ lp8(group) ‖ lp8(room) ‖ salt(16)))"},
		{"starter_node", hx(host.nodeID())}, {"group", group}, {"room", room}, {"salt", hx(salt)},
		{"call_id", callID},
		{"same_inputs_other_starter", O{{"starter_node", hx(outsider.nodeID())}, {"call_id", other}}},
		{"group_call_empty_room", O{{"room", ""}, {"call_id", doorCallID(host.nodeID(), group, "", salt)}}},
		{"boundary_group_ab_room_c", ambA}, {"boundary_group_a_room_bc", ambB},
	}

	// sequences: the challenge is one-shot, and a join that fails after it was looked up still takes it
	type step struct {
		desc string
		raw  []byte
		want string
	}
	runSeq := func(name string, steps []step) O {
		c := clone(base, func(*doorContext) {})
		var ss []any
		for _, st := range steps {
			got := doorVerify(st.raw, &c)
			check(got == st.want, "door sequence "+name+": "+st.desc+": got "+got+", wanted "+st.want)
			v := "accept"
			if st.want != "" {
				v = "refuse"
			}
			ss = append(ss, O{{"description", st.desc}, {"ticket", hx(st.raw)}, {"verdict", v}, {"reason_for_tests", st.want}})
		}
		return O{{"name", name}, {"context", "the context of the case host-opens, taken once for the whole sequence"}, {"steps", ss}}
	}
	sequences := []any{
		runSeq("challenge-is-one-shot", []step{{"first join", good.sign(host), ""}, {"the same ticket again", good.sign(host), "no such challenge"}}),
		runSeq("failed-join-still-takes-the-challenge", []step{
			{"a ticket signed by no one, for the challenge", with(func(t *doorTicket) { t.openerAkey = outsider.akey() }).sign(outsider), "signer"},
			{"the starter's good ticket for the same challenge", good.sign(host), "no such challenge"}}),
	}

	// the manifest
	seat := func(s signer, tag string) doorEntry {
		return doorEntry{peer: doorSeed(tag + " device"), extra: doorSeed(tag + " sk")[:8]}
	}
	seats := []doorEntry{seat(host, "host"), seat(admin, "admin"), {peer: peer, extra: doorSeed("knocker sk")[:8]}}
	mf := doorManifest{callID: callID, starter: host.nodeID(), salt: salt, seq: 41, epoch: 7, seats: seats,
		removed: []doorEntry{{peer: doorSeed("kicked device"), extra: u16(37)}},
		grace:   []doorEntry{{peer: doorSeed("dormant device"), extra: []byte{44}}}}
	mfBytes := mf.bytes()
	mfSig := mf.sign(coordinator)
	check(ed25519.Verify(coordinator.pub, cat([]byte(doorManifestDomain), mfBytes), mfSig), "manifest signature")
	wrongBody := append([]byte(nil), mfBytes...)
	wrongBody[len(wrongBody)-1] ^= 1
	check(!ed25519.Verify(coordinator.pub, cat([]byte(doorManifestDomain), wrongBody), mfSig), "a changed manifest does not verify")
	manifest := O{
		{"layout", "\"EFDM\" ‖ ver(1) ‖ lp8(call_id) ‖ starter_node(32) ‖ salt(16) ‖ seq(u64) ‖ epoch(u64) ‖ n(u8) ‖ n×(peer(32) ‖ sk_fp(8)) ‖ k(u8) ‖ k×(peer(32) ‖ age_s(u16)) ‖ g(u8) ‖ g×(peer(32) ‖ left_s(u8)); each list sorted ascending by peer, at most 64 entries; sig = Ed25519(coordinator device key, \"" + doorManifestDomain + "\" ‖ bytes)"},
		{"coordinator_device_public_key", hx(coordinator.pub)},
		{"bytes", hx(mfBytes)}, {"sig", hx(mfSig)},
		{"v1_door_blob", base64.RawURLEncoding.EncodeToString(cat(mfBytes, mfSig))},
		{"v1_door_blob_note", "the 0.3.x v1 manifest JSON carries these bytes and the signature (64 bytes after them) as one opaque base64url string in the member door_blob; the JSON layer never reads it (services.md §9.4.13)"},
		{"seats", len(seats)}, {"removed", 1}, {"grace", 1},
		{"one_bit_changed", O{{"bytes", hx(wrongBody)}, {"verdict", "refuse"}}},
		{"seat_order_does_not_matter", func() string {
			rev := mf
			rev.seats = []doorEntry{seats[2], seats[0], seats[1]}
			check(bytes.Equal(rev.bytes(), mfBytes), "entries are sorted before they are written")
			return "the encoder sorts every list by peer, so the same seats give the same bytes"
		}()},
	}

	// the announcements: metadata bodies after the prefix "fogcall2:"
	j := func(v any) string {
		b, err := json.Marshal(v)
		must(err)
		return string(b)
	}
	startFields := map[string]any{"v": 1, "k": "call", "g": group, "r": room, "c": callID, "d": hx(peer), "f": hx(host.nodeID()), "dv": 1, "sl": hx(salt)}
	aliveFields := map[string]any{"v": 1, "k": "alive", "g": group, "r": room, "c": callID, "d": hx(peer), "f": hx(host.nodeID()), "dv": 1, "sl": hx(salt)}
	knockFields := map[string]any{"v": 1, "k": "knock", "g": group, "r": room, "c": callID, "kp": hx(doorSeed("knocker device for knock")), "ch": hx(ch)}
	tkRaw := good.sign(host)
	// a knock that carries the challenges of four asked devices: issuer(32) then challenge(16), four times
	var offers []byte
	for i := 0; i < 4; i++ {
		offers = append(offers, doorSeed("issuer " + string(rune('a'+i)))[:32]...)
		offers = append(offers, doorSeed("challenge " + string(rune('a'+i)))[:16]...)
	}
	knockOffers := map[string]any{"v": 1, "k": "knock", "g": group, "r": room, "c": callID, "kp": hx(doorSeed("knocker device for knock")), "ch": hx(offers)}
	admitFields := map[string]any{"v": 1, "k": "admit", "g": group, "r": room, "c": callID,
		"tk": base64.RawURLEncoding.EncodeToString(tkRaw)}
	// the largest admit the door allows: 64-byte group and room, a 67-character call id, the largest ticket
	longName := string(bytes.Repeat([]byte("x"), doorMaxField))
	bigTicket := doorTicket{ver: doorVer, callID: callID, group: longName, room: longName, peer: peer, knockerNode: knocker.nodeID(),
		openerAkey: host.akey(), challenge: ch}.sign(host)
	biggest := j(map[string]any{"v": 1, "k": "admit", "g": longName, "r": longName, "c": doorIDPrefix + hex.EncodeToString(make([]byte, 32)),
		"tk": base64.RawURLEncoding.EncodeToString(bigTicket)})
	check(len(bigTicket) <= doorMaxTicket, "the largest ticket fits")
	check(len("fogcall2:"+biggest) <= 1024, "the largest admit fits the metadata limit")
	check(len(base64.RawURLEncoding.EncodeToString(bigTicket)) <= 540, "tk fits its limit")
	msgs := O{
		{"prefix", "fogcall2:"},
		{"call", j(startFields)}, {"alive", j(aliveFields)}, {"knock", j(knockFields)}, {"knock_four_offers", j(knockOffers)}, {"admit", j(admitFields)},
		{"largest_admit_metadata_bytes", len("fogcall2:" + biggest)},
		{"largest_ticket_bytes", len(bigTicket)},
	}

	return O{
		{"description", "the door of a voice room, services.md §9.4: bound call ids, door tickets (with the context the coordinator verifies them in), the door manifest and the announcements"},
		{"seeds", doorSeeds.o},
		{"keys", O{{"host_akey", hx(host.akey())}, {"admin_akey", hx(admin.akey())}, {"outsider_akey", hx(outsider.akey())},
			{"knocker_node", hx(knocker.nodeID())}}},
		{"ticket_layout", "\"EFDT\" ‖ ver(1) ‖ lp8(call_id) ‖ lp8(group) ‖ lp8(room) ‖ peer(32) ‖ knocker_node(32) ‖ opener_akey(33) ‖ challenge(16) ‖ sig(64); sig = Ed25519(opener key, \"" + doorTicketDomain + "\" ‖ every byte before sig). The ticket carries no time: the coordinator's challenge is the term, and it counts its age on its own clock"},
		{"note", "the signature domains are constants of the generator and of the specification; the generator cannot catch a typo in them, the implementation's test does"},
		{"call_id", ids},
		{"tickets", out},
		{"sequences", sequences},
		{"door_manifest", manifest},
		{"messages", msgs},
	}
}
