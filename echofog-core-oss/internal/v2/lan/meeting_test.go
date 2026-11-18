package lan

import (
	"testing"
	"time"
)

type fakeContacts struct {
	committed, removed map[[32]byte]bool
}

func newFakeContacts() *fakeContacts {
	return &fakeContacts{committed: map[[32]byte]bool{}, removed: map[[32]byte]bool{}}
}
func (f *fakeContacts) Commit(n [32]byte) error { f.committed[n] = true; return nil }
func (f *fakeContacts) Remove(n [32]byte)       { f.removed[n] = true }

type fakeRevoker struct{ revoked map[[32]byte]int }

func (f *fakeRevoker) RevokeContact(n [32]byte) error { f.revoked[n]++; return nil }

func newMeeting(t *testing.T) (*Meeting, *fakeContacts, *fakeRevoker, *testClock) {
	clk := &testClock{t: epoch0}
	c, r := newFakeContacts(), &fakeRevoker{revoked: map[[32]byte]int{}}
	return NewMeeting(MeetingConfig{Now: clk.Now, Revoker: r, Contacts: c, Timeout: 60 * time.Second}), c, r, clk
}

// R17/R25: no contact without a local confirmation; decline, timeout and mismatch revoke the pass.
func TestMeetingConfirmCommitsOnlyOnConfirm(t *testing.T) {
	m, c, r, _ := newMeeting(t)
	n := [32]byte{1}
	d := m.Begin(n, []byte("binding"))
	if len(d) != 6 || m.Pending() != 1 {
		t.Fatalf("digits %q pending %d", d, m.Pending())
	}
	if len(c.committed) != 0 {
		t.Fatal("committed before the user confirmed")
	}
	if err := m.Confirm(n); err != nil || !c.committed[n] || m.Pending() != 0 || len(r.revoked) != 0 {
		t.Fatalf("confirm: err=%v committed=%v", err, c.committed[n])
	}
	if m.Confirm(n) == nil {
		t.Fatal("confirm without a pending contact must fail")
	}
}

func TestMeetingDeclineRevokesPass(t *testing.T) {
	m, c, r, _ := newMeeting(t)
	n := [32]byte{2}
	m.Begin(n, []byte("b"))
	m.Decline(n)
	if c.committed[n] || !c.removed[n] || r.revoked[n] != 1 || m.Pending() != 0 {
		t.Fatalf("decline: committed=%v removed=%v revoked=%d", c.committed[n], c.removed[n], r.revoked[n])
	}
}

func TestMeetingTimeoutRevokesPass(t *testing.T) {
	m, c, r, clk := newMeeting(t)
	n := [32]byte{3}
	m.Begin(n, []byte("b"))
	clk.Add(59 * time.Second)
	if m.Sweep() != 0 {
		t.Fatal("timed out early")
	}
	clk.Add(2 * time.Second)
	if m.Sweep() != 1 || c.committed[n] || r.revoked[n] != 1 {
		t.Fatal("timeout did not remove and revoke")
	}
	if m.Confirm(n) == nil {
		t.Fatal("confirm after timeout must fail")
	}
}

func TestMeetingDigitsFollowBinding(t *testing.T) {
	m1, _, _, _ := newMeeting(t)
	m2, _, _, _ := newMeeting(t)
	if m1.Begin([32]byte{1}, []byte("x")) != m2.Begin([32]byte{9}, []byte("x")) {
		t.Fatal("both ends must show the same digits for the same binding")
	}
	if m1.Begin([32]byte{2}, []byte("x")) == m2.Begin([32]byte{3}, []byte("y")) {
		t.Fatal("a man in the middle (other binding) must show other digits")
	}
}
