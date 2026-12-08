package convlog

import (
	"bytes"
	"testing"
)

// A device restored from the phrase learns from its copy of the logs which lane numbers its account has used, and goes
// on above them: the others read what it writes there.
func TestTheHighestOwnLaneIsReadFromEveryConversation(t *testing.T) {
	f, x := newAccount(t), newAccount(t)
	rules := testRules{founder: f.id}
	lf := groupReplica(t, f, rules)
	one, two := Group("own-lane-one"), Group("own-lane-two")
	restored := groupReplica(t, x, rules)
	if n, err := restored.HighestOwnLane(); err != nil || n != 0 {
		t.Fatalf("an empty log: %d %v", n, err)
	}
	for _, g := range []struct {
		c    Conv
		lane byte
	}{{one, 2}, {two, 5}} {
		base := member(t, lf, g.c, roster(f, "owner", x, "member"))
		lost := device(t, x, rules, g.lane)
		ingest(t, lost, g.c, base)
		r, _ := say(t, lost, g.c, "from the lost device")
		ingest(t, lf, g.c, r)
		ingest(t, restored, g.c, base, r)
	}
	// another author's lanes do not count
	lf.SetLane(func() []byte { return []byte{9} })
	r, _ := say(t, lf, one, "mine")
	ingest(t, restored, one, r)
	if n, err := restored.HighestOwnLane(); err != nil || n != 5 {
		t.Fatalf("lanes 2 and 5 of this account: %d %v", n, err)
	}
	restored.SetLane(func() []byte { return bytes.Repeat([]byte{6}, laneLen) })
	back, _ := say(t, restored, one, "back")
	ingest(t, lf, one, back)
	if !texts(t, lf, one)["back"] {
		t.Fatal("the third node does not read the restored device")
	}
	noForks(t, "the third node", lf, one)
}
