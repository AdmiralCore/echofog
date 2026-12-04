package node

import (
	"testing"
	"time"

	coreNode "github.com/echofog/echofog-core/pkg/node"
	"github.com/stretchr/testify/require"
)

// "Only contacts may write", as the window saves it, holds on protocol 2 from the next message.
func TestV2ContactsOnlySettingKeepsStrangersOut(t *testing.T) {
	a, b := newV2Pair(t)
	bNode, aNode := befriend(t, a, b)
	require.NoError(t, b.api.DeleteContact(aNode))
	require.NoError(t, b.api.SetPrivacy(PrivacyDTO{Messages: coreNode.WhoContacts, Calls: coreNode.WhoContacts}))

	_, err := a.api.ChatSend(ChatRef{Kind: "dm", ID: bNode}, SendRequest{Text: "здравствуйте"})
	require.NoError(t, err)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		reqs, err := b.api.GetMessageRequests()
		require.NoError(t, err)
		require.Empty(t, reqs, "a stranger's message makes no request")
	}

	require.NoError(t, b.api.SetPrivacy(PrivacyDTO{Messages: coreNode.WhoEveryone, Calls: coreNode.WhoContacts}))
	_, err = a.api.ChatSend(ChatRef{Kind: "dm", ID: bNode}, SendRequest{Text: "ещё раз"})
	require.NoError(t, err)
	eventually(t, "with everyone allowed the request waits", func() bool {
		reqs, err := b.api.GetMessageRequests()
		return err == nil && len(reqs) == 1
	})

	n, err := b.api.DismissAllMessageRequests()
	require.NoError(t, err)
	require.Equal(t, 1, n)
	reqs, err := b.api.GetMessageRequests()
	require.NoError(t, err)
	require.Empty(t, reqs)
}
