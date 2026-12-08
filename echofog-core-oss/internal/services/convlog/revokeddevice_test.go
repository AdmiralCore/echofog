package convlog

// 1124: after the primary device records a removal in a group, what the removed device signs does not count at any
// copy; what it had signed before stays. The threat is a stolen device running the ordinary app (services.md, threat
// model): one that forges lists with the account key is not stopped.

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// multi is an account on several devices.
type multi struct {
	account
	acc *identity.Account
}

func newMulti(t *testing.T) multi {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	acc, err := identity.FromMaster(priv.Seed(), pub, 0)
	if err != nil {
		t.Fatal(err)
	}
	var pk types.PeerPublicKey
	copy(pk[:], acc.Public().Key())
	return multi{account: account{pub: acc.Public().Key(), id: types.PeerPubKeyToID(pk)}, acc: acc}
}

type dev struct {
	key  *identity.Device
	lane uint32
	log  *Log
}

// device is one device of m with its own copy of the log.
func (m multi) device(t *testing.T, rules testRules, lane uint32) dev {
	t.Helper()
	k, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	l := New(memStore(t), m.pub, m.acc.Sign)
	l.SetGroupRules(rules)
	l.SetLane(func() []byte { return []byte{byte(lane)} })
	l.SetDeviceSigner(k.Sign)
	return dev{key: k, lane: lane, log: l}
}

// list is the account's device list; the first device is the primary one.
func (m multi) list(t *testing.T, seq, reset uint64, removed []dev, devices ...dev) []byte {
	t.Helper()
	var entries []identity.DeviceEntry
	for i, d := range devices {
		entries = append(entries, identity.DeviceEntry{Key: d.key.Public(), Added: time.Unix(1, 0), Primary: i == 0, Lane: d.lane})
	}
	var gone [][]byte
	for _, d := range removed {
		gone = append(gone, d.key.Public())
	}
	raw, err := m.acc.SealDeviceListWith(seq, uint64(time.Now().Add(time.Hour).Unix()), entries, gone, reset)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func record(t *testing.T, d dev, c Conv, list []byte) []byte {
	t.Helper()
	raw, _, err := d.log.NoteDevices(c, list)
	if err != nil || raw == nil {
		t.Fatalf("record: %v %v", raw != nil, err)
	}
	return raw
}

type revokedWorld struct {
	rules                 testRules
	c                     Conv
	before, after, record []byte
	history               [][]byte
	beforeID, afterID     EventID
	ban, honest           []byte
	honestID              EventID
	y                     account
}

// world: an admin with a primary device and a second one; the second one writes, is removed, and writes and bans
// without having learnt of it.
func newRevokedWorld(t *testing.T) revokedWorld {
	t.Helper()
	owner, admin, y := newAccount(t), newMulti(t), newAccount(t)
	w := revokedWorld{rules: testRules{founder: owner.id}, c: Group("removed-device"), y: y}
	lo := groupReplica(t, owner, w.rules)
	start := member(t, lo, w.c, roster(owner, "owner", admin.account, "admin", y, "member"))
	primary, second := admin.device(t, w.rules, 1), admin.device(t, w.rules, 2)
	ingest(t, primary.log, w.c, start)
	ingest(t, second.log, w.c, start)
	w.before, w.beforeID = say(t, second.log, w.c, "while still a device of the account")
	ingest(t, primary.log, w.c, w.before)
	w.record = record(t, primary, w.c, admin.list(t, 2, 0, []dev{second}, primary))
	w.after, w.afterID = say(t, second.log, w.c, "from a device the account removed")
	w.ban = member(t, second.log, w.c, &MemberBody{Action: MemberBan, Member: y.pub})
	w.honest, w.honestID = say(t, primary.log, w.c, "from the device that stays")
	w.history = [][]byte{start}
	return w
}

func (w revokedWorld) check(t *testing.T, l *Log) {
	t.Helper()
	if _, ok := l.Message(w.c, w.beforeID); !ok {
		t.Error("what the device wrote before its removal is gone")
	}
	if _, ok := l.Message(w.c, w.afterID); ok {
		t.Error("the removed device wrote")
	}
	if _, ok := l.Message(w.c, w.honestID); !ok {
		t.Error("the device that stays cannot write")
	}
	if len(l.Banned(w.c)) != 0 {
		t.Error("the removed device banned")
	}
}

func TestARemovedDeviceDoesNotCount(t *testing.T) {
	w := newRevokedWorld(t)
	for name, order := range map[string][][]byte{
		"record first": {w.before, w.record, w.after, w.ban, w.honest},
		"record last":  {w.before, w.after, w.ban, w.honest, w.record},
		"backwards":    {w.honest, w.ban, w.after, w.record, w.before},
	} {
		t.Run(name, func(t *testing.T) {
			l := groupReplica(t, newAccount(t), w.rules)
			ingest(t, l, w.c, w.history...)
			for _, raw := range order {
				_, _, _ = l.Ingest(w.c, raw) // a refused event is kept without effect
			}
			l.RebuildIfNeeded(w.c)
			w.check(t, l)
		})
	}
}

// A takeover is named in the group, once.
func TestATakeoverIsNamedInTheGroup(t *testing.T) {
	owner, x := newAccount(t), newMulti(t)
	rules := testRules{founder: owner.id}
	c := Group("takeover")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
	old, taken := x.device(t, rules, 1), x.device(t, rules, 2)
	ingest(t, taken.log, c, start)
	rec := record(t, taken, c, x.list(t, 5, 5, []dev{old}, taken))
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, start, rec)
	for i := 0; i < 2; i++ {
		page, _, err := l.History(c, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, m := range page {
			if m.Type == MsgTypeSystem && m.Metadata == TakeoverMetadata {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("takeover named %d times", n)
		}
		l.mu.Lock()
		_, err = l.rebuildLocked(c, l.bc(c.ID))
		l.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
}

// A record counts only when the primary device of its list signed it.
func TestARecordOfAnotherDeviceDoesNotCount(t *testing.T) {
	owner, x := newAccount(t), newMulti(t)
	rules := testRules{founder: owner.id}
	c := Group("not-primary")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
	primary, second := x.device(t, rules, 1), x.device(t, rules, 2)
	ingest(t, primary.log, c, start)
	ingest(t, second.log, c, start)
	said, id := say(t, primary.log, c, "hello")
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, start, said)
	// the second device replays a list that names the primary one, with itself removed from nothing
	raw, _, _ := second.log.NoteDevices(c, x.list(t, 3, 0, []dev{primary}, primary))
	if raw != nil {
		_, _, _ = l.Ingest(c, raw)
		l.RebuildIfNeeded(c)
	}
	if _, ok := l.Message(c, id); !ok {
		t.Fatal("a record the primary device did not sign took its message away")
	}
}

// The lists the primary device really makes (numbered, a removal, a takeover) are records the group takes.
func TestTheListsOfTheAccountMakeRecords(t *testing.T) {
	owner, x := newAccount(t), newMulti(t)
	rules := testRules{founder: owner.id}
	c := Group("real-lists")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
	p, s := x.device(t, rules, 1), x.device(t, rules, 2)
	now := time.Now()
	read := func(raw []byte, err error) *objects.DeviceList {
		if err != nil {
			t.Fatal(err)
		}
		dl, err := objects.VerifyKeptDeviceList(raw)
		if err != nil {
			t.Fatal(err)
		}
		return dl
	}
	two := read(x.acc.SealDeviceList(1, uint64(now.Add(time.Hour).Unix()), []identity.DeviceEntry{
		{Key: p.key.Public(), Added: now, Primary: true}, {Key: s.key.Public(), Added: now}}))
	numbered := read(x.acc.NumberDeviceList(two, p.key.Public(), 0, now))
	removed := read(x.acc.IssueDeviceListWithout(numbered, [][]byte{s.key.Public()}, 0, p.key.Public(), now))
	for name, tc := range map[string]struct {
		by   dev
		list *objects.DeviceList
	}{
		"a removal":  {p, removed},
		"a takeover": {s, read(x.acc.ResetDeviceList(numbered, s.key.Public(), 1, now))},
	} {
		d := tc.by
		d.log = New(memStore(t), x.pub, x.acc.Sign)
		d.log.SetGroupRules(rules)
		d.log.SetDeviceSigner(d.key.Sign)
		lane := byte(0)
		for _, e := range tc.list.Devices() {
			if bytes.Equal(e.GetKey(), d.key.Public()) {
				lane = byte(e.GetLane())
			}
		}
		d.log.SetLane(func() []byte { return []byte{lane} })
		ingest(t, d.log, c, start)
		if _, _, err := d.log.NoteDevices(c, tc.list.Env.Raw); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if again, _, err := d.log.NoteDevices(c, tc.list.Env.Raw); err != nil || again != nil {
			t.Fatalf("%s: recorded twice: %v", name, err)
		}
	}
}

// From the first record of an account in a group on, an event without the signature of a device does not count:
// whether the account has one device left, or the record is a takeover that names nobody to remove.
func TestAfterARecordTheDeviceSignatureIsRequired(t *testing.T) {
	for name, takeover := range map[string]bool{"one device left": false, "a takeover removing nobody": true} {
		t.Run(name, func(t *testing.T) {
			owner, x := newAccount(t), newMulti(t)
			rules := testRules{founder: owner.id}
			c := Group("signature-required")
			lo := groupReplica(t, owner, rules)
			start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
			p, s := x.device(t, rules, 1), x.device(t, rules, 2)
			ingest(t, p.log, c, start)
			list := x.list(t, 2, 0, []dev{s}, p)
			if takeover {
				list = x.list(t, 2, 2, nil, p)
			}
			rec := record(t, p, c, list)
			l := groupReplica(t, newAccount(t), rules)
			ingest(t, l, c, start, rec)
			for _, lane := range [][]byte{nil, {1}, {7}} { // lane 0, the lane of another device, a new one
				bare := New(memStore(t), x.pub, x.acc.Sign)
				bare.SetGroupRules(rules)
				bare.SetLane(func() []byte { return lane })
				ingest(t, bare, c, start)
				raw, id := say(t, bare, c, "unsigned by a device")
				_, _, _ = l.Ingest(c, raw)
				if _, ok := l.Message(c, id); ok {
					t.Errorf("lane %v: an event without a device signature counts", lane)
				}
			}
			raw, id := say(t, p.log, c, "signed")
			ingest(t, l, c, raw)
			if _, ok := l.Message(c, id); !ok {
				t.Fatal("the device that stays cannot write")
			}
		})
	}
}

// The record carries the keys and the lanes of the devices, not a hash of the list: a copy that never saw the list
// checks the signatures by the record alone.
func TestTheRecordCarriesTheKeysOfTheDevices(t *testing.T) {
	w := newRevokedWorld(t)
	e, _, err := Decode(w.record)
	if err != nil {
		t.Fatal(err)
	}
	var body DevicesBody
	if err := proto.Unmarshal(e.Body, &body); err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyKeptDeviceList(body.List)
	if err != nil || len(dl.Devices()) == 0 || len(dl.Devices()[0].GetKey()) == 0 || dl.Devices()[0].GetLane() == 0 || len(dl.Revoked()) != 1 {
		t.Fatalf("the record: %v", err)
	}
}

// takeovers are n records of x, each a takeover of its own.
func takeovers(t *testing.T, x multi, rules testRules, c Conv, start []byte, n int) (out [][]byte) {
	t.Helper()
	p := x.device(t, rules, 1)
	ingest(t, p.log, c, start)
	for i := 0; i < n; i++ {
		at := time.Now().Add(-time.Duration(n-i) * 25 * time.Hour) // a takeover a day at most
		p.log.now = func() time.Time { return at }
		out = append(out, record(t, p, c, x.list(t, uint64(5+i), uint64(5+i), nil, p)))
	}
	return out
}

func notices(t *testing.T, l *Log, c Conv) (n int) {
	t.Helper()
	page, _, err := l.History(c, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page {
		if m.Metadata == TakeoverMetadata {
			n++
		}
	}
	return n
}

// A record of one who is no member where it stands shows nothing and costs nothing; a member's takeovers are not
// named without end.
func TestTakeoverNoticesAreBounded(t *testing.T) {
	for name, banned := range map[string]bool{"banned": true, "member": false} {
		t.Run(name, func(t *testing.T) {
			owner, x := newAccount(t), newMulti(t)
			rules := testRules{founder: owner.id}
			c := Group("notices")
			lo := groupReplica(t, owner, rules)
			start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
			l := groupReplica(t, newAccount(t), rules)
			ingest(t, l, c, start)
			want := maxTakeoverNotices
			recs := takeovers(t, x, rules, c, start, 5)
			if banned {
				want = 0
				ingest(t, l, c, member(t, lo, c, &MemberBody{Action: MemberBan, Member: x.pub}))
			}
			rebuilt := false
			l.OnChange(func(ch Change) { rebuilt = rebuilt || ch.Rebuilt })
			for _, raw := range recs {
				_, _, _ = l.Ingest(c, raw)
			}
			if got := notices(t, l, c); got != want {
				t.Errorf("%d notices, want %d", got, want)
			}
			if rebuilt {
				t.Error("the conversation was computed again")
			}
		})
	}
}

// Two takeovers an hour apart: every copy keeps both and ends in one state whatever the order, and the group names
// one of them.
func TestTwoTakeoversInAnHourAreKeptAndNamedOnce(t *testing.T) {
	owner, x := newAccount(t), newMulti(t)
	rules := testRules{founder: owner.id}
	c := Group("twice")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
	one, two := x.device(t, rules, 1), x.device(t, rules, 2)
	ingest(t, one.log, c, start)
	ingest(t, two.log, c, start)
	hourAgo := time.Now().Add(-time.Hour)
	one.log.now = func() time.Time { return hourAgo }
	first := record(t, one, c, x.list(t, 5, 5, nil, one))
	ingest(t, two.log, c, first)
	second := record(t, two, c, x.list(t, 6, 6, []dev{one}, two))
	late, lateID := say(t, one.log, c, "from the device taken from")
	var states []string
	for _, order := range [][][]byte{{first, second, late}, {second, late, first}, {late, second, first}} {
		l := groupReplica(t, newAccount(t), rules)
		ingest(t, l, c, start)
		for _, raw := range order {
			if _, _, err := l.Ingest(c, raw); errors.Is(err, ErrQuota) {
				t.Fatalf("a takeover is not kept: %v", err)
			}
		}
		l.RebuildIfNeeded(c)
		page, _, err := l.History(c, "", 50)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range page {
			ids = append(ids, m.ID)
		}
		meta, _ := l.Meta(c)
		_, said := l.Message(c, lateID)
		if said || notices(t, l, c) != 1 {
			t.Fatalf("the removed device wrote: %v, notices %d", said, notices(t, l, c))
		}
		states = append(states, fmt.Sprint(ids, meta.VV, len(l.membersOf(l.bc(c.ID)).records)))
	}
	if states[0] != states[1] || states[0] != states[2] {
		t.Fatalf("the copies differ: %q", states)
	}
}

// An ordinary removal takes nothing away: the conversation is not computed again for it.
func TestARemovalThatTakesNothingDoesNotRebuild(t *testing.T) {
	owner, x := newAccount(t), newMulti(t)
	rules := testRules{founder: owner.id}
	c := Group("cheap")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
	p, s := x.device(t, rules, 1), x.device(t, rules, 2)
	ingest(t, p.log, c, start)
	ingest(t, s.log, c, start)
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, start)
	for i := 0; i < 20; i++ {
		raw, _ := say(t, s.log, c, "before")
		ingest(t, p.log, c, raw)
		ingest(t, l, c, raw)
	}
	rec := record(t, p, c, x.list(t, 2, 0, []dev{s}, p))
	rebuilt := false
	l.OnChange(func(ch Change) { rebuilt = rebuilt || ch.Rebuilt })
	ingest(t, l, c, rec)
	if rebuilt {
		t.Fatal("computed again")
	}
}

// An earlier takeover that comes after a later one takes the notice over, even though it changes nothing of what
// counts: the conversation is computed again, or the copy would name both.
func TestAnEarlierTakeoverArrivingLateIsWeighedAgain(t *testing.T) {
	owner, x := newAccount(t), newMulti(t)
	rules := testRules{founder: owner.id}
	c := Group("overtaken")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", x.account, "member"))
	one, two := x.device(t, rules, 1), x.device(t, rules, 2)
	ingest(t, one.log, c, start)
	ingest(t, two.log, c, start)
	first := record(t, one, c, x.list(t, 5, 5, nil, one))
	// the second stands later by the clock, and does not name the first: nothing else would tell the copy
	said, _ := say(t, lo, c, "the clock moves on")
	ingest(t, two.log, c, said)
	second := record(t, two, c, x.list(t, 6, 6, nil, two))
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, start, said, second, first)
	if got := notices(t, l, c); got != 1 {
		t.Fatalf("%d notices, want 1", got)
	}
}
