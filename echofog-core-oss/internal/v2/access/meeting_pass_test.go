package access_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/lan"
)

type meetingContacts struct{ committed, removed int }

func (c *meetingContacts) Commit([32]byte) error { c.committed++; return nil }
func (c *meetingContacts) Remove([32]byte)       { c.removed++ }

// R25 on the real access manager (auto-lan.md §11.2, acceptance U2): after the redemption issued a personal pass, a
// decline or a timeout of the meeting revokes that pass, so a photographer who redeemed first with a valid secret
// keeps no access; a confirmation keeps it.
func TestMeetingDeclineAndTimeoutRevokeTheRealPass(t *testing.T) {
	for _, c := range []struct {
		name   string
		finish func(m *lan.Meeting, r *rig, n [32]byte)
		keeps  bool
	}{
		{"decline", func(m *lan.Meeting, _ *rig, n [32]byte) { m.Decline(n) }, false},
		{"timeout", func(m *lan.Meeting, r *rig, _ [32]byte) { r.clock.Advance(61 * time.Second); m.Sweep() }, false},
		{"confirm", func(m *lan.Meeting, _ *rig, n [32]byte) { _ = m.Confirm(n) }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			ctx := t.Context()
			minted, err := r.mgr.Mint(ctx, access.MintOptions{})
			if err != nil {
				t.Fatal(err)
			}
			client := r.clientNode(t)
			red, _ := redeem(t, r, minted, client)
			node := client.account.Public().ID()
			contacts := &meetingContacts{}
			m := lan.NewMeeting(lan.MeetingConfig{
				Now: r.clock.Now, Contacts: contacts, Timeout: 60 * time.Second,
				Revoker: lan.RevokerFunc(func(n [32]byte) error { _, err := r.mgr.RevokeContact(ctx, n); return err }),
			})
			m.Begin(node, []byte("channel binding"))
			if _, ok := r.mgr.LookupPass(red.PassID[:], r.clock.Now()); !ok {
				t.Fatal("the pass is not valid before the decision")
			}
			c.finish(m, r, node)
			if _, ok := r.mgr.LookupPass(red.PassID[:], r.clock.Now()); ok != c.keeps {
				t.Fatalf("pass valid=%v after %s, want %v", ok, c.name, c.keeps)
			}
		})
	}
}
