package node

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// restoreStand is two desktops without a listener behind an entry node, contacts of each other, with
// messages both ways; then c is lost and restored from its phrase into an empty data directory.
// lostGaveTheLink says which side's link made them contacts: it decides who holds whose pass.
// While c is lost, a writes whileLost to it.
func restoreStand(t *testing.T, lostGaveTheLink bool, whileLost string) (entry, a, restored *v2Peer) {
	t.Helper()
	entry = newV2Entry(t)
	a, c := newV2Client(t, "keeps"), newV2Client(t, "lost")
	a.start()
	c.start()
	joinEntry(t, a, entry)
	joinEntry(t, c, entry)
	if lostGaveTheLink {
		v2ReachContacts(t, c, a)
	} else {
		v2ReachContacts(t, a, c)
	}
	c.api.StopNode()
	if whileLost != "" {
		_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: c.wantNode()}, SendRequest{Text: whileLost})
		require.NoError(t, err)
	}

	restored = restoredV2Peer(t, "restored", c.mnemonic)
	asClient(restored)
	restored.start()
	takeOverAccount(t, restored)
	joinEntry(t, restored, entry)
	require.Equal(t, c.wantNode(), restored.wantNode(), "the same account")
	contacts, err := restored.api.GetContacts()
	require.NoError(t, err)
	require.Empty(t, contacts, "contacts are not in the phrase")
	return entry, a, restored
}

// openLinkOf makes who add the contact of owner by the link owner hands out now.
func openLinkOf(t *testing.T, who, owner *v2Peer) {
	t.Helper()
	var link string
	require.Eventually(t, func() bool {
		st, err := owner.api.GetAccessStatus()
		if err != nil {
			return false
		}
		link = st.Link
		return link != ""
	}, 10*time.Second, 100*time.Millisecond, "a contact link")
	var err error
	require.Eventually(t, func() bool {
		var node string
		node, err = who.api.JoinInvite(link)
		return err == nil && node == owner.wantNode()
	}, 30*time.Second, time.Second, "the link opens")
	require.NoError(t, err)
}

func restartBoth(t *testing.T, entry, a, b *v2Peer) {
	t.Helper()
	a.api.stopV2()
	b.api.stopV2()
	require.NoError(t, a.api.startV2())
	require.NoError(t, b.api.startV2())
	joinEntry(t, a, entry)
	joinEntry(t, b, entry)
}

// The restored account adds the contact by the contact's link. The contact does nothing: it already
// has this account, takes its new device from the session and can write first, also after both
// restart.
func TestV2RestoredAccountAddsAContactAndThatIsEnough(t *testing.T) {
	for name, lostGaveTheLink := range map[string]bool{
		"the contact had given the link":  false,
		"the lost one had given the link": true,
	} {
		t.Run(name, func(t *testing.T) {
			entry, a, restored := restoreStand(t, lostGaveTheLink, "написано, пока тебя не было")

			openLinkOf(t, restored, a)

			v2SendAndSee(t, a, restored, "A пишет восстановленному, сам ничего не добавляя")
			eventually(t, "what a wrote while c was lost arrives", func() bool {
				return v2HasMessage(restored, ChatRef{Kind: "dm", ID: a.wantNode()}, "написано, пока тебя не было")
			})
			v2SendAndSee(t, restored, a, "и восстановленный отвечает")

			restartBoth(t, entry, a, restored)
			v2SendAndSee(t, a, restored, "A пишет первым после перезапуска обоих")
			v2SendAndSee(t, restored, a, "и снова ответ")
		})
	}
}

// The other way round: the contact opens the new link of the restored account and writes. To the
// restored account, which has no contacts, that is a message request; accepting it is all it does.
func TestV2ContactOpensTheLinkOfTheRestoredAccountAndThatIsEnough(t *testing.T) {
	for name, lostGaveTheLink := range map[string]bool{
		"the contact had given the link":  false,
		"the lost one had given the link": true,
	} {
		t.Run(name, func(t *testing.T) {
			_, a, restored := restoreStand(t, lostGaveTheLink, "")

			openLinkOf(t, a, restored)

			v2SendAndSee(t, a, restored, "A пишет по новой ссылке восстановленного")
			contacts, err := restored.api.GetContacts()
			require.NoError(t, err)
			require.Empty(t, contacts, "a stranger is not added by writing")
			eventually(t, "the restored account has a message request from the contact", func() bool {
				requests, err := restored.api.GetMessageRequests()
				return err == nil && len(requests) == 1 && requests[0].PeerID == a.wantNode()
			})
			require.NoError(t, restored.api.AcceptMessageRequest(a.wantNode(), ""))
			v2SendAndSee(t, restored, a, "и получает ответ")
		})
	}
}
