package v2api

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// searchMessenger records how the search was asked and answers one hit.
type searchMessenger struct {
	canMessenger
	asked *app.ChatRef
	all   bool
}

func (f *searchMessenger) ChatSearch(_ context.Context, ref *app.ChatRef, q, cursor string, limit int) (app.SearchPage, error) {
	f.asked, f.all = ref, ref == nil
	return app.SearchPage{
		Hits: []app.SearchHit{{Ref: app.ChatRef{Kind: "group", ID: "g"}, Message: convlog.Message{ID: "m", Text: "привет мир", Author: "a"}, Snippet: "привет мир", Marks: [][2]int{{0, 6}}}},
		Next: "n",
	}, nil
}

func TestChatSearchWithoutAKindSearchesEveryChat(t *testing.T) {
	f := &searchMessenger{canMessenger: canMessenger{rights: map[string]convlog.Rights{"": canMember}}}
	b := NewMsgBackend(f)
	p, err := b.ChatSearch(ChatRef{}, "привет", "", 10)
	require.NoError(t, err)
	require.True(t, f.all, "no kind: every chat")
	require.Len(t, p.Hits, 1)
	require.Equal(t, "n", p.Next)
	require.Equal(t, ChatRef{Kind: "group", ID: "g"}, p.Hits[0].Ref)
	require.Equal(t, [][2]int{{0, 6}}, p.Hits[0].Marks)
	require.NotNil(t, p.Hits[0].Message.Can, "the message carries what the menu may do")

	_, err = b.ChatSearch(canGroup, "привет", "", 10)
	require.NoError(t, err)
	require.False(t, f.all)
	require.Equal(t, AppRef(canGroup), *f.asked)
}
