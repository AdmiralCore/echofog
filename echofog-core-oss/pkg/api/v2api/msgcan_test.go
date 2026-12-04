package v2api

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// canMessenger answers what the message menu needs: a page of messages and the rights behind them.
type canMessenger struct {
	Messenger
	msgs     []convlog.Message
	info     app.GroupInfo
	rights   map[string]convlog.Rights // by channel
	writable bool
	subs     *func(app.ConvChange)
}

func (f canMessenger) NodeOfPeer(s string) (string, bool) { return s, true }
func (f canMessenger) page() []convlog.Message            { return append([]convlog.Message(nil), f.msgs...) }
func (f canMessenger) ChatHistory(context.Context, app.ChatRef, string, int) (app.ChatPage, error) {
	return app.ChatPage{Messages: f.page()}, nil
}
func (f canMessenger) ChatThread(context.Context, app.ChatRef, string, string, int) (app.ChatPage, error) {
	return app.ChatPage{Messages: f.page()}, nil
}
func (f canMessenger) ChatPins(context.Context, app.ChatRef) ([]convlog.Message, error) {
	return f.page(), nil
}
func (f canMessenger) ChatThreads(context.Context, app.ChatRef) ([]convlog.Message, error) {
	return f.page(), nil
}
func (f canMessenger) ChatMessage(context.Context, app.ChatRef, string) (convlog.Message, error) {
	return f.msgs[0], nil
}
func (f canMessenger) ChatSend(context.Context, app.ChatRef, app.SendReq) (convlog.Message, error) {
	return f.msgs[0], nil
}
func (f canMessenger) GroupInfoOf(string) (app.GroupInfo, error) { return f.info, nil }
func (f canMessenger) GroupRights(_, channel string) (convlog.Rights, error) {
	return f.rights[channel], nil
}
func (f canMessenger) GroupJoinRequests(string) ([]app.JoinRequest, error) { return nil, nil }
func (f canMessenger) DMWritable(string) bool                              { return f.writable }
func (f canMessenger) SubscribeChats(fn func(app.ConvChange)) func() {
	*f.subs = fn
	return func() {}
}

var (
	canGroup  = ChatRef{Kind: app.KindGroup, ID: "g"}
	canDirect = ChatRef{Kind: app.KindDM, ID: "n"}
	// a plain member who may pin, and a moderator
	canMember = convlog.Rights{Member: true, Send: true, React: true, Pin: true}
	canMod    = convlog.Rights{Member: true, Send: true, React: true, Pin: true, Moderate: true}
	canFull   = convlog.MsgCan{Edit: true, Delete: true, Pin: true, React: true, Reply: true}
)

func canMsgs() []convlog.Message {
	return []convlog.Message{
		{ID: "ownText", Mine: true, Kind: "text"},
		{ID: "ownFile", Mine: true, Kind: "file"},
		{ID: "otherText", Kind: "text"},
		{ID: "otherFile", Kind: "file"},
		{ID: "comment", Mine: true, Kind: "text", Thread: "ownText"},
		{ID: "gone", Mine: true, Kind: "text", Deleted: true},
	}
}

func canOfPage(t *testing.T, f canMessenger, ref ChatRef) map[string]convlog.MsgCan {
	t.Helper()
	p, err := NewMsgBackend(f).ChatHistory(ref, "", 50)
	require.NoError(t, err)
	out := map[string]convlog.MsgCan{}
	for _, m := range p.Messages {
		out[m.ID] = m.Can
	}
	return out
}

func TestMessagesOfAGroupCarryWhatTheRoleAllows(t *testing.T) {
	f := canMessenger{msgs: canMsgs(), rights: map[string]convlog.Rights{"": canMember}}
	got := canOfPage(t, f, canGroup)
	require.Equal(t, canFull, got["ownText"])
	require.Equal(t, convlog.MsgCan{Delete: true, Pin: true, React: true, Reply: true}, got["ownFile"])
	require.Equal(t, convlog.MsgCan{Pin: true, React: true, Reply: true}, got["otherText"])
	require.Equal(t, convlog.MsgCan{Pin: true, React: true, Reply: true}, got["otherFile"])
	require.Equal(t, convlog.MsgCan{Edit: true, Delete: true, React: true, Reply: true}, got["comment"], "a comment is not pinned")
	require.Equal(t, convlog.MsgCan{}, got["gone"])

	f.rights[""] = canMod
	got = canOfPage(t, f, canGroup)
	require.True(t, got["otherFile"].Delete, "a moderator deletes what others wrote")
	require.False(t, got["otherText"].Edit)

	f.rights[""] = convlog.Rights{Member: true}
	got = canOfPage(t, f, canGroup)
	require.Equal(t, convlog.MsgCan{Edit: true, Delete: true}, got["ownText"], "no rights of the role, only the author's own")
	require.Equal(t, convlog.MsgCan{}, got["otherText"])
}

func TestMessagesOfAChannelCarryTheRightsOfThatChannel(t *testing.T) {
	f := canMessenger{msgs: []convlog.Message{{ID: "main", Kind: "text"}, {ID: "side", Kind: "text", Channel: "c1"}},
		rights: map[string]convlog.Rights{"": canMember, "c1": {Member: true, React: true}}}
	got := canOfPage(t, f, canGroup)
	require.Equal(t, convlog.MsgCan{Pin: true, React: true, Reply: true}, got["main"])
	require.Equal(t, convlog.MsgCan{React: true}, got["side"])
}

func TestAClosedOrAwaitedGroupOffersNothing(t *testing.T) {
	for name, info := range map[string]app.GroupInfo{"closed": {Closed: true}, "awaited": {Pending: true}} {
		f := canMessenger{msgs: canMsgs(), info: info, rights: map[string]convlog.Rights{"": canMod}}
		for id, c := range canOfPage(t, f, canGroup) {
			require.Equal(t, convlog.MsgCan{}, c, name+" "+id)
		}
	}
}

func TestMessagesOfADirectChat(t *testing.T) {
	f := canMessenger{msgs: canMsgs(), writable: true}
	got := canOfPage(t, f, canDirect)
	require.Equal(t, canFull, got["ownText"])
	require.Equal(t, convlog.MsgCan{Delete: true, Pin: true, React: true, Reply: true}, got["ownFile"])
	require.Equal(t, convlog.MsgCan{Pin: true, React: true, Reply: true}, got["otherText"])
	require.Equal(t, convlog.MsgCan{Pin: true, React: true, Reply: true}, got["otherFile"])

	f.writable = false // a stranger's request, a blocked contact
	for id, c := range canOfPage(t, f, canDirect) {
		require.Equal(t, convlog.MsgCan{}, c, id)
	}
}

func TestEveryWayAMessageReachesTheWindowCarriesCan(t *testing.T) {
	var push func(app.ConvChange)
	f := canMessenger{msgs: canMsgs()[:1], rights: map[string]convlog.Rights{"": canMember}, subs: &push}
	b := NewMsgBackend(f)

	p, err := b.ChatThread(canGroup, "r", "", 10)
	require.NoError(t, err)
	require.Equal(t, canFull, p.Messages[0].Can, "thread")
	pins, err := b.ChatPins(canGroup)
	require.NoError(t, err)
	require.Equal(t, canFull, pins[0].Can, "pins")
	threads, err := b.ChatThreads(canGroup)
	require.NoError(t, err)
	require.Equal(t, canFull, threads[0].Can, "followed threads")
	one, err := b.ChatMessage(canGroup, "ownText")
	require.NoError(t, err)
	require.Equal(t, canFull, one.Can, "one message")
	sent, err := b.ChatSend(canGroup, SendRequest{Text: "x"})
	require.NoError(t, err)
	require.Equal(t, canFull, sent.Can, "just sent")

	var got ConvChange
	b.SubscribeConversations(func(c ConvChange) { got = c })
	last := f.msgs[0]
	push(app.ConvChange{Ref: AppRef(canGroup), Conversation: app.ConvEntry{Ref: AppRef(canGroup), Last: &last}, Messages: f.page()})
	require.Equal(t, canFull, got.Messages[0].Can, "a change")
	require.NotNil(t, got.Conversation.Last)
	require.Equal(t, canFull, got.Conversation.Last.Can, "the last message of the row")
}

func (m canMessenger) GroupTimeoutUntil(string) (int64, error) { return 0, nil }
