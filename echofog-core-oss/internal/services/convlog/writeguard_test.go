package convlog

import (
	"errors"
	"testing"
)

// A device that may only read (the account is open on another device, MULTIDEVICE-1) writes no event of its own, in a
// chat or a group, and still takes in what others and its own account's other device sent.
func TestAReadOnlyDeviceAppendsNothing(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	c := Group("readonly-device")
	lf, lx := groupReplica(t, f, rules), groupReplica(t, x, rules)
	ingest(t, lx, c, member(t, lf, c, roster(f, "owner", x, "member")))

	var readOnly error = ErrReadOnlyDevice
	lx.SetWriteGuard(func() error { return readOnly })
	if _, _, err := lx.AppendMessage(c, "from the second device", 0, "", EventID{}, EventID{}); !errors.Is(err, ErrReadOnlyDevice) {
		t.Fatalf("a read-only device wrote: %v", err)
	}
	raw, id := say(t, lf, c, "from the first")
	ingest(t, lx, c, raw)
	if _, _, err := lx.AppendReact(c, id, "👍", true); !errors.Is(err, ErrReadOnlyDevice) {
		t.Fatalf("a read-only device reacted: %v", err)
	}
	if !texts(t, lx, c)["from the first"] {
		t.Fatal("a read-only device did not take in a message")
	}
	// made the primary device: it writes at once, and its sequence has no gap
	readOnly = nil
	if _, _, err := lx.AppendMessage(c, "now the primary one", 0, "", EventID{}, EventID{}); err != nil {
		t.Fatalf("after the change: %v", err)
	}
	if got := lx.AuthorSeq(c, x.id); got != 1 {
		t.Fatalf("the author's sequence is %d: the refused writes left a gap", got)
	}
}
