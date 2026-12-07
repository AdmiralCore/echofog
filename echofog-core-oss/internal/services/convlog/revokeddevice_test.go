package convlog

// 1124: what the log can tell about the device that wrote an event. Every device of an account signs with the
// account key, and the lane is the writer's own word, so a copy the account removed writes as any other.

import "testing"

// This states what holds today; an event that names its device by a signature of that device will turn it red.
func TestTheLogCannotTellADeviceFromAnother(t *testing.T) {
	owner, admin, y := newAccount(t), newAccount(t), newAccount(t)
	rules := testRules{founder: owner.id}
	c := Group("removed-device")
	lo := groupReplica(t, owner, rules)
	start := member(t, lo, c, roster(owner, "owner", admin, "admin", y, "member"))
	// the admin's second device, removed from the account since; it claims the lane of the first
	removed := groupReplica(t, admin, rules)
	removed.SetLane(func() []byte { return []byte{1} })
	ingest(t, removed, c, start)
	ban := member(t, removed, c, &MemberBody{Action: MemberBan, Member: y.pub})
	l := groupReplica(t, newAccount(t), rules)
	ingest(t, l, c, start, ban)
	if len(l.Banned(c)) != 1 {
		t.Fatal("the log told the removed device apart: see 1124")
	}
}
