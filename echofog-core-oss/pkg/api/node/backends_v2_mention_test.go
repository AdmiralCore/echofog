package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// The node IDs a message names reach the application, and so does "@all".
func TestV2ChatSendCarriesTheMentions(t *testing.T) {
	api, f := newMsgApi(t)
	_, err := api.ChatSend(ChatRef{Kind: "group", ID: groupID}, SendRequest{Text: "@Боб @all", Mentions: []string{nodeBob}, MentionAll: true})
	require.NoError(t, err)
	require.Equal(t, app.SendReq{Text: "@Боб @all", Mentions: []string{nodeBob}, MentionAll: true}, f.sent)
}

// A refused mention is said in words: no right to "@all", or somebody who cannot be told apart.
func TestV2ChatSendRefusedMentionsAreSaid(t *testing.T) {
	api, f := newMsgApi(t)
	ref := ChatRef{Kind: "group", ID: groupID}
	f.fail = convlog.ErrForbidden
	_, err := api.ChatSend(ref, SendRequest{Text: "@all", MentionAll: true})
	require.EqualError(t, err, "Для этого действия не хватает прав")
	f.fail = app.ErrBadMessage
	_, err = api.ChatSend(ref, SendRequest{Text: "@x", Mentions: []string{hexNode(0x77)}})
	require.EqualError(t, err, "Не удалось узнать, кто упомянут: уберите упоминание и повторите")
	_, err = api.ChatSend(ref, SendRequest{Text: "x"})
	require.EqualError(t, err, "Сообщение не найдено или указано неверно", "another refusal keeps its words")
}
