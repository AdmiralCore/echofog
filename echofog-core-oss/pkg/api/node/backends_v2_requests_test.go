package node

import (
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// The conditional "not built" answers inside real methods (achievements, the telephone game, the recap)
// stand for a layer that cannot do the thing. The app layer of the running node can: these lines keep it so.
var (
	_ v2api.AchievementSource = (*app.App)(nil)
	_ phoneApp                = (*app.App)(nil)
	_ wrappedSource           = (*app.App)(nil)
)

// A running protocol 2 node answers every call that can say "not built" while a layer is missing: the
// chat layer, the recap, the telephone game and the entry-node list.
func TestV2RunningNodeAnswersTheConditionalCalls(t *testing.T) {
	a := newV2Peer(t, "a")
	a.other = a
	a.start()

	_, err := a.api.ChatAchievements()
	require.NoError(t, err)
	_, err = a.api.v2msg()
	require.NoError(t, err)
	st, err := a.api.GetBootstrapNodes()
	require.NoError(t, err)
	require.Equal(t, 2, st.Protocol)

	// each of these may refuse its argument, but never as "not built"
	_, errWrapped := a.api.ChatWrapped("no-such-group", "2026-03")
	_, errPhone := a.api.PhoneGame(ChatRef{Kind: "dm", ID: "00"}, "00")
	errAdd := a.api.AddBootstrapNode("not an entry")
	errRemove := a.api.RemoveBootstrapNode("not an entry")
	errEnable := a.api.SetBootstrapNodeEnabled(0, true)
	_, errCheck := a.api.CheckBootstrapNode("not an entry")
	errApply := a.api.ApplyBootstrapList([]byte("not a list"))
	for _, e := range []error{errWrapped, errPhone, errAdd, errRemove, errEnable, errCheck, errApply} {
		require.NotErrorIs(t, e, ErrV2NotBuilt)
	}
}

// A message from somebody outside the contacts arrives over the real chat/2 service. It waits as a
// request: no answer until it is accepted.
func TestV2MessageRequestFromAStranger(t *testing.T) {
	a, b := newV2Pair(t)
	// a has b in its contacts and b has no a: for b, a is a stranger. b still knows a's keys, as a
	// running node does once chat/2 has looked up a sender (chat.KnownDir puts the device list into
	// the card book); the directory of these tests does not fill the book, a session does.
	aSeesB, bSeesA := befriend(t, a, b)
	bNode, aNode := aSeesB, bSeesA
	require.NoError(t, b.api.DeleteContact(aNode))
	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: bNode}, SendRequest{Text: "здравствуйте"})
	require.NoError(t, err)

	var row ConversationDTO
	eventually(t, "b sees the stranger's chat", func() bool {
		rows, err := b.api.Conversations()
		if err != nil {
			return false
		}
		for _, r := range rows {
			if r.PeerID == aNode && r.Request && r.Last != nil {
				row = r
				return true
			}
		}
		return false
	})
	require.False(t, row.Can.Send, "a request is read only until it is accepted")
	require.True(t, row.Asks, "it waits for a decision: the window draws the request bar")

	reqs, err := b.api.GetMessageRequests()
	require.NoError(t, err)
	require.Len(t, reqs, 1)
	require.Equal(t, aNode, reqs[0].PeerID)
	require.Positive(t, reqs[0].Last)
	require.Less(t, reqs[0].Last, int64(1e11), "seconds, as on protocol 1")

	// the answer accepts the request: the contact is mutual from then on
	_, err = b.api.ChatSend(ChatRef{Kind: "dm", ID: aNode}, SendRequest{Text: "ответ"})
	require.NoError(t, err)
	contacts, err := b.api.GetContacts()
	require.NoError(t, err)
	require.Len(t, contacts, 1)
	require.Equal(t, aNode, contacts[0].PeerID)
	reqs, err = b.api.GetMessageRequests()
	require.NoError(t, err)
	require.Empty(t, reqs)
	eventually(t, "a gets the answer", func() bool {
		page, err := a.api.ChatHistory(ChatRef{Kind: "dm", ID: bNode}, "", 20)
		if err != nil {
			return false
		}
		for _, m := range page.Messages {
			if m.Text == "ответ" {
				return true
			}
		}
		return false
	})

	// once a contact, there is nothing to dismiss
	err = b.api.DismissMessageRequest(aNode)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrV2NotBuilt)

	// a former contact one has written to is not a contact, but asks nothing: no bar, and the history stays
	require.NoError(t, b.api.DeleteContact(aNode))
	rows, err := b.api.Conversations()
	require.NoError(t, err)
	var seen bool
	for _, r := range rows {
		if r.PeerID == aNode {
			seen = true
			require.True(t, r.Request, "not a contact")
			require.False(t, r.Asks, "nothing waits for a decision")
			require.False(t, r.Can.Send)
		}
	}
	require.True(t, seen)
	require.Error(t, b.api.DismissMessageRequest(aNode))
}

// Removing a stranger's request takes the chat away.
func TestV2DismissedMessageRequestIsGone(t *testing.T) {
	a, b := newV2Pair(t)
	bNode, aNode := befriend(t, a, b)
	require.NoError(t, b.api.DeleteContact(aNode))
	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: bNode}, SendRequest{Text: "здравствуйте"})
	require.NoError(t, err)
	eventually(t, "the request waits", func() bool {
		reqs, err := b.api.GetMessageRequests()
		return err == nil && len(reqs) == 1
	})
	require.NoError(t, b.api.DismissMessageRequest(aNode))
	rows, err := b.api.Conversations()
	require.NoError(t, err)
	for _, r := range rows {
		require.NotEqual(t, aNode, r.PeerID, "the dismissed chat is gone")
	}
	_, err = b.api.ChatSend(ChatRef{Kind: "dm", ID: aNode}, SendRequest{Text: "ответ"})
	require.Error(t, err, "a dismissed request is not accepted by an answer")
}
