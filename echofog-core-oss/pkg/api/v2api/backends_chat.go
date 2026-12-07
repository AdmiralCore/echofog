package v2api

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
)

// The protocol 2 chats domain (T11.3d): the methods of chatBackend over the app layer. The DTOs and
// the events are the ones the frontend already knows (BACKENDS.md): ChatMessage, ConversationDTO,
// ConvChange. Messages name people by the node ID, as the contacts and the members of a group do.

func AppRef(r ChatRef) app.ChatRef { return app.ChatRef{Kind: r.Kind, ID: r.ID, Channel: r.Channel} }

func chatRef(r app.ChatRef) ChatRef { return ChatRef{Kind: r.Kind, ID: r.ID, Channel: r.Channel} }

// peerNames turns the peer ids a message names people by into node IDs, asking the app once per id.
// An id the app does not know stays as it is.
type peerNames struct {
	app  Messenger
	memo map[string]string
}

func (b *MsgBackend) names() *peerNames { return &peerNames{app: b.app, memo: map[string]string{}} }

func (p *peerNames) of(s string) string {
	if s == "" {
		return ""
	}
	if n, ok := p.memo[s]; ok {
		return n
	}
	n, ok := p.app.NodeOfPeer(s)
	if !ok {
		n = s
	}
	p.memo[s] = n
	return n
}

func (p *peerNames) list(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = p.of(s)
	}
	return out
}

// msg copies a message of the log with every person named by the node ID. The log hands out shared
// slices, so the copy never writes into the original.
func (p *peerNames) msg(m convlog.Message) ChatMessage {
	m.Author, m.DeletedBy, m.PinnedBy = p.of(m.Author), p.of(m.DeletedBy), p.of(m.PinnedBy)
	m.Mentions = p.list(m.Mentions)
	if m.Poll != nil {
		pv := *m.Poll
		pv.Options = make([]convlog.PollOption, len(m.Poll.Options))
		for i, o := range m.Poll.Options {
			o.By = p.list(o.By)
			pv.Options[i] = o
		}
		m.Poll = &pv
	}
	if m.Reactions != nil {
		rs := make([]convlog.Reaction, len(m.Reactions))
		for i, r := range m.Reactions {
			r.By = p.list(r.By)
			rs[i] = r
		}
		m.Reactions = rs
	}
	return m
}

func (p *peerNames) msgs(in []convlog.Message) []ChatMessage {
	out := make([]ChatMessage, 0, len(in))
	for _, m := range in {
		out = append(out, p.msg(m))
	}
	return out
}

func (b *MsgBackend) page(ref ChatRef, p app.ChatPage, err error) (ChatPage, error) {
	if err != nil {
		return ChatPage{}, Err(err)
	}
	return ChatPage{Messages: b.fillCan(AppRef(ref), b.names().msgs(p.Messages)), Next: p.Next}, nil
}

func (b *MsgBackend) ChatHistory(ref ChatRef, cursor string, limit int) (ChatPage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	p, err := b.app.ChatHistory(ctx, AppRef(ref), cursor, limit)
	return b.page(ref, p, err)
}

func (b *MsgBackend) ChatThread(ref ChatRef, root, cursor string, limit int) (ChatPage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	p, err := b.app.ChatThread(ctx, AppRef(ref), root, cursor, limit)
	return b.page(ref, p, err)
}

func (b *MsgBackend) ChatPins(ref ChatRef) ([]ChatMessage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	ms, err := b.app.ChatPins(ctx, AppRef(ref))
	if err != nil {
		return nil, Err(err)
	}
	return b.fillCan(AppRef(ref), b.names().msgs(ms)), nil
}

// ChatSearch looks for words in the text of one chat (ref) or of every chat (ref with no Kind).
func (b *MsgBackend) ChatSearch(ref ChatRef, query, cursor string, limit int) (ChatSearchPage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	var r *app.ChatRef
	if ref.Kind != "" {
		ar := AppRef(ref)
		r = &ar
	}
	p, err := b.app.ChatSearch(ctx, r, query, cursor, limit)
	if err != nil {
		return ChatSearchPage{}, Err(err)
	}
	names := b.names()
	out := ChatSearchPage{Hits: make([]ChatSearchHit, 0, len(p.Hits)), Next: p.Next}
	for _, h := range p.Hits {
		hr := chatRef(h.Ref)
		m := b.fillCan(h.Ref, []ChatMessage{names.msg(h.Message)})[0]
		out.Hits = append(out.Hits, ChatSearchHit{Ref: hr, Message: m, Snippet: h.Snippet, Marks: h.Marks})
	}
	return out, nil
}

func (b *MsgBackend) ChatMessage(ref ChatRef, id string) (ChatMessage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	m, err := b.app.ChatMessage(ctx, AppRef(ref), id)
	if err != nil {
		return ChatMessage{}, Err(err)
	}
	return b.one(AppRef(ref), m), nil
}

func (b *MsgBackend) ChatSend(ref ChatRef, req SendRequest) (ChatMessage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	// The optional drawing is checked before anything is written: a layer must point at the
	// original, and no limit of docs/protocol/v2/doodles.md may be exceeded.
	if err := b.checkDoodle(ctx, ref, req); err != nil {
		return ChatMessage{}, Err(err)
	}
	m, err := b.app.ChatSend(ctx, AppRef(ref), app.SendReq{Text: req.Text, Metadata: req.Metadata, ReplyTo: req.ReplyTo, Thread: req.Thread,
		Mentions: req.Mentions, MentionAll: req.MentionAll})
	if err != nil {
		// somebody named whose key is not known refuses the whole message: say what to take out
		if m.ID == "" && len(req.Mentions) > 0 && errors.Is(err, app.ErrBadMessage) {
			return ChatMessage{}, &UserError{Msg: "Не удалось узнать, кто упомянут: уберите упоминание и повторите"}
		}
		// the message is written and queued even when the send failed: the UI repeats the sending,
		// it does not write the message again (the app returns it together with the error)
		if m.ID != "" {
			return b.one(AppRef(ref), m), Err(err)
		}
		return ChatMessage{}, Err(err)
	}
	return b.one(AppRef(ref), m), nil
}

// ChatForward passes a message of src on to dst with the "forwarded from" mark.
func (b *MsgBackend) ChatForward(src ChatRef, msgID string, dst ChatRef) (ChatMessage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	m, err := b.app.ChatForward(ctx, AppRef(src), msgID, AppRef(dst))
	if err != nil {
		// as for ChatSend: a message already written comes back with the error of its sending
		if m.ID != "" {
			return b.names().msg(m), Err(err)
		}
		return ChatMessage{}, Err(err)
	}
	return b.names().msg(m), nil
}

func (b *MsgBackend) ChatEdit(ref ChatRef, id, text string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatEdit(ctx, AppRef(ref), id, text))
}

func (b *MsgBackend) ChatDelete(ref ChatRef, id string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatDelete(ctx, AppRef(ref), id))
}

func (b *MsgBackend) ChatReact(ref ChatRef, id, emoji string, on bool) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatReact(ctx, AppRef(ref), id, emoji, on))
}

func (b *MsgBackend) ChatPin(ref ChatRef, id string, on bool) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatPin(ctx, AppRef(ref), id, on))
}

// PollRequest is a new poll.
type PollRequest struct {
	Question string   `json:"question"`
	Options  []string `json:"options"`
	Multi    bool     `json:"multi"`
	ClosesAt int64    `json:"closesAt,omitempty"`
	ReplyTo  string   `json:"replyTo,omitempty"`
	Thread   string   `json:"thread,omitempty"`
}

func (b *MsgBackend) ChatPollSend(ref ChatRef, req PollRequest) (ChatMessage, error) {
	ctx, cancel := Ctx()
	defer cancel()
	m, err := b.app.ChatPollSend(ctx, AppRef(ref), app.PollReq{Question: req.Question, Options: req.Options, Multi: req.Multi, ClosesAt: req.ClosesAt, ReplyTo: req.ReplyTo, Thread: req.Thread})
	if err != nil {
		if m.ID != "" {
			return b.one(AppRef(ref), m), Err(err)
		}
		return ChatMessage{}, Err(err)
	}
	return b.one(AppRef(ref), m), nil
}

func (b *MsgBackend) ChatPollVote(ref ChatRef, id string, choices []int) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatPollVote(ctx, AppRef(ref), id, choices))
}

func (b *MsgBackend) ChatPollClose(ref ChatRef, id string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatPollClose(ctx, AppRef(ref), id))
}

func (b *MsgBackend) ChatMarkRead(ref ChatRef, id string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(b.app.ChatMarkRead(ctx, AppRef(ref), id))
}

// ---- the chat list ---------------------------------------------------------------------------------------------

// canOf is what I may do in a chat. A stranger's chat and a blocked contact's are read only; a group
// that has not let me in is too.
func canOf(e app.ConvEntry, rights convlog.Rights, hasRights bool, mutedUntil int64) ConvCan {
	if e.Ref.Kind == app.KindGroup {
		if !hasRights {
			return ConvCan{}
		}
		return ConvCan{Send: rights.Send, Files: rights.Media, Links: rights.Links, Threads: rights.Threads, React: rights.React,
			Pin: rights.Pin, Manage: rights.Manage, Channels: rights.Manage, Roles: rights.Roles, Invite: rights.Invite,
			Call: rights.Voice, Stream: rights.Stream, SlowFree: rights.Moderate || rights.Manage, Info: rights.Info, MentionAll: rights.MentionAll, MutedUntil: mutedUntil}
	}
	if e.Request || e.Blocked {
		return ConvCan{}
	}
	return ConvCan{Send: true, Files: true, Links: true, Threads: true, React: true, Pin: true, Call: true, Stream: true}
}

// row builds one entry of the chat list; info is the group's line for a group.
func (b *MsgBackend) row(p *peerNames, e app.ConvEntry, info *app.GroupInfo) ConversationDTO {
	out := ConversationDTO{Ref: chatRef(e.Ref), Conv: e.Conv, LastTS: e.LastTS, Unread: e.Unread, MutedUntil: e.MutedUntil, Request: e.Request, Asks: e.Asks,
		Upgraded: e.Upgraded, Kind: e.Kind, Name: e.Name, PeerID: e.PeerID, PubKey: e.PeerID, Online: e.Online, Blocked: e.Blocked, HidesPresence: e.HidesPresence, ByLink: e.ByLink, Restoring: e.Restoring}
	if len(e.Avatar) > 0 {
		out.Avatar = base64.StdEncoding.EncodeToString(e.Avatar)
	}
	if e.Last != nil {
		m := p.msg(*e.Last)
		out.Last = &m
	}
	if e.Ref.Kind != app.KindGroup {
		out.Can = canOf(e, convlog.Rights{}, false, 0)
		out.LastSeen = lastSeen(b.app, e)
		if out.Last != nil && !e.Request && !e.Blocked {
			out.Last.Can = msgCan(*out.Last, convlog.DMRights)
		}
		return out
	}
	out.PeerID, out.PubKey = "", ""
	var rights convlog.Rights
	var have bool
	var mutedUntil int64
	out.Description = e.Description
	if len(e.Photo) > 0 {
		out.Avatar = base64.StdEncoding.EncodeToString(e.Photo) // the group's picture, the same for all
	}
	if info != nil {
		out.Title, out.Role, out.Members = info.Title, info.Role, info.Members
		out.Closed = info.Closed
		out.Ended = info.Ended
		if info.Pending {
			out.Pending, out.PendingUntil, out.PendingExpired = "admission", info.PendingUntil, info.PendingExpired
			if info.PendingNobody {
				out.Pending = "nobody" // no member who may let us in is there
			}
		} else if r, err := b.app.GroupRights(e.Ref.ID, ""); err == nil {
			rights, have = r, true
			if until, err := b.app.GroupTimeoutUntil(e.Ref.ID); err == nil {
				mutedUntil = until
			}
			if reqs, err := b.app.GroupJoinRequests(e.Ref.ID); err == nil {
				out.Requests = len(reqs)
			}
		}
	}
	out.Can = canOf(e, rights, have, mutedUntil)
	if out.Last != nil && have && !out.Closed {
		if out.Last.Channel != "" {
			rights = b.chatRights(e.Ref, out.Last.Channel)
		}
		out.Last.Can = msgCan(*out.Last, rights)
	}
	return out
}

func (b *MsgBackend) Conversations() ([]ConversationDTO, error) {
	list, err := b.app.Conversations()
	if err != nil {
		return nil, Err(err)
	}
	groups := map[string]app.GroupInfo{}
	if gs, err := b.app.Groups(); err == nil {
		for _, g := range gs {
			groups[g.ID] = g
		}
	}
	p := b.names()
	out := make([]ConversationDTO, 0, len(list))
	for _, e := range list {
		var info *app.GroupInfo
		if g, ok := groups[e.Ref.ID]; ok && e.Ref.Kind == app.KindGroup {
			info = &g
		}
		out = append(out, b.row(p, e, info))
	}
	return out, nil
}

func (b *MsgBackend) ChatRows() ([]ConversationDTO, error) { return b.Conversations() }

// SubscribeConversations delivers every change of a chat; a later subscription replaces the earlier one.
func (b *MsgBackend) SubscribeConversations(cb func(ConvChange)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancelConv != nil {
		b.cancelConv()
		b.cancelConv = nil
	}
	if cb == nil {
		return
	}
	b.cancelConv = b.app.SubscribeChats(func(c app.ConvChange) { cb(b.convChange(c)) })
}

func (b *MsgBackend) convChange(c app.ConvChange) ConvChange {
	p := b.names()
	var info *app.GroupInfo
	if c.Ref.Kind == app.KindGroup {
		if g, err := b.app.GroupInfoOf(c.Ref.ID); err == nil {
			info = &g
		}
	}
	return ConvChange{Ref: chatRef(c.Ref), Conversation: b.row(p, c.Conversation, info), Messages: b.fillCan(c.Ref, p.msgs(c.Messages)),
		Reload: c.Reload, Rev: c.Rev, Prefs: c.Prefs}
}

// ---- the calls of v1 that have no more to say ---------------------------------------------------------------

// SendMessage is the plain message call of v1: a message to a contact.
func (b *MsgBackend) SendMessage(pubKeyHex string, text string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(AsContact(pubKeyHex, func(node string) error {
		_, err := b.app.ChatSend(ctx, app.ChatRef{Kind: app.KindDM, ID: node}, app.SendReq{Text: text})
		return err
	}))
}

// GetMessages is the history call of v1, over the direct chat.
func (b *MsgBackend) GetMessages(contactID string, limit int, beforeTimestamp uint64) ([]dto.MessageDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	page, err := b.app.ChatHistory(ctx, app.ChatRef{Kind: app.KindDM, ID: contactID}, "", limit)
	if err != nil {
		return nil, Err(err)
	}
	p := b.names()
	out := make([]dto.MessageDTO, 0, len(page.Messages))
	for _, m := range page.Messages {
		if beforeTimestamp != 0 && uint64(m.TS) >= beforeTimestamp {
			continue
		}
		out = append(out, dto.MessageDTO{ID: m.ID, IsMine: m.Mine, SenderID: p.of(m.Author), TargetID: contactID, Type: dto.MsgTypeText,
			Text: m.Text, Metadata: m.Metadata, Timestamp: m.TS, ReplyToID: m.ReplyTo, State: m.State})
	}
	return out, nil
}

// MessageHandler stays closed: a new message of v2 is told by the change of its chat (conv:change).
func (b *MsgBackend) MessageHandler() <-chan *dto.MessageDTO {
	return ClosedChannel[*dto.MessageDTO]()
}

// OnMessageState tells every new state of an own message, so that its ticks move without the chat being
// read again; a later subscription replaces the earlier one, nil stops it.
func (b *MsgBackend) OnMessageState(cb func(MessageStateDTO)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancelState != nil {
		b.cancelState()
		b.cancelState = nil
	}
	if cb == nil {
		return
	}
	b.cancelState = b.app.SubscribeStates(func(s app.MessageState) {
		d := MessageStateDTO{ID: s.ID, State: s.State, Reason: s.Reason}
		if s.Peer != [32]byte{} {
			d.PeerID = hex.EncodeToString(s.Peer[:])
		}
		cb(d)
	})
}

// ---- attachments -----------------------------------------------------------------------------------------------

// ChatAttachments lists a chat's media, files and links (every text channel of a group), newest first.
func (b *MsgBackend) ChatAttachments(ref ChatRef) (ChatAttachments, error) {
	ctx, cancel := Ctx()
	defer cancel()
	channels := []string{ref.Channel}
	if ref.Kind == app.KindGroup {
		channels = []string{""}
		if chs, err := b.app.GroupChannels(ref.ID); err == nil {
			for _, ch := range chs {
				if !ch.Voice && !ch.Category && ch.ID != "" {
					channels = append(channels, ch.ID)
				}
			}
		}
	}
	p := b.names()
	out := ChatAttachments{Media: []ChatMessage{}, Files: []ChatMessage{}, Links: []ChatLink{}}
	seen := 0
	for _, ch := range channels {
		cursor := ""
		for seen < AttachmentScan {
			r := AppRef(ref)
			r.Channel = ch
			page, err := b.app.ChatHistory(ctx, r, cursor, 200)
			if err != nil {
				if seen == 0 && ch == channels[0] {
					return ChatAttachments{}, Err(err)
				}
				break
			}
			for _, m := range page.Messages {
				seen++
				if m.Deleted {
					continue
				}
				if m.File != nil {
					if IsMedia(m.File.Mime, m.File.Name) {
						out.Media = append(out.Media, p.msg(m))
					} else {
						out.Files = append(out.Files, p.msg(m))
					}
				}
				for _, u := range LinkRe.FindAllString(m.Text, 20) {
					out.Links = append(out.Links, ChatLink{URL: strings.TrimRight(u, ".,;:!?)]}"), MessageID: m.ID, Author: p.of(m.Author), Mine: m.Mine, TS: m.TS})
				}
			}
			if page.Next == "" {
				break
			}
			cursor = page.Next
		}
	}
	return out, nil
}

// ---- saved messages (T11.3e): kept on this device by the app layer, never sent --------------------------------

func savedDTO(m app.SavedMessage) dto.SavedMessageDTO {
	return dto.SavedMessageDTO{ID: m.ID, ChatID: m.ChatID, ChatName: m.ChatName, MsgID: m.MsgID, Channel: m.Channel, Thread: m.Thread,
		Sender: m.Sender, Mine: m.Mine, Text: m.Text, FileName: m.FileName, FileSize: m.FileSize, Ts: m.TS, SavedAt: m.SavedAt}
}

func (b *MsgBackend) SaveMessage(m dto.SavedMessageDTO) (dto.SavedMessageDTO, error) {
	s, err := b.app.SaveMessage(app.SavedMessage{ChatID: m.ChatID, ChatName: m.ChatName, MsgID: m.MsgID, Channel: m.Channel, Thread: m.Thread,
		Sender: m.Sender, Mine: m.Mine, Text: m.Text, FileName: m.FileName, FileSize: m.FileSize, TS: m.Ts})
	if err != nil {
		return dto.SavedMessageDTO{}, Err(err)
	}
	return savedDTO(s), nil
}

func (b *MsgBackend) UnsaveMessage(id string) error { return Err(b.app.UnsaveMessage(id)) }

func (b *MsgBackend) ListSavedMessages() ([]dto.SavedMessageDTO, error) {
	list, err := b.app.ListSavedMessages()
	if err != nil {
		return nil, Err(err)
	}
	out := make([]dto.SavedMessageDTO, 0, len(list))
	for _, m := range list {
		out = append(out, savedDTO(m))
	}
	return out, nil
}

func (b *MsgBackend) SetChatMutedUntil(ref ChatRef, until int64) error {
	return Err(b.app.ChatMuteUntil(AppRef(ref), until))
}

func (b *MsgBackend) ChatMutedUntil(ref ChatRef) (int64, error) {
	u, err := b.app.ChatMutedUntil(AppRef(ref))
	return u, Err(err)
}

// ChatLocalNotice is a service line of a direct chat that only this device shows: its code and time (milliseconds).
type ChatLocalNotice struct {
	Code string `json:"code"`
	At   int64  `json:"at"`
}

// ChatLocalNotices are those lines, oldest first; a group has none.
func (b *MsgBackend) ChatLocalNotices(ref ChatRef) ([]ChatLocalNotice, error) {
	out := []ChatLocalNotice{}
	r := AppRef(ref)
	if r.Kind == app.KindGroup {
		return out, nil
	}
	lines, err := b.app.LocalNotices(r.ID)
	if err != nil {
		return nil, Err(err)
	}
	for _, n := range lines {
		out = append(out, ChatLocalNotice{Code: n.Code, At: n.At})
	}
	return out, nil
}

// ---- notifications, followed threads (T7.7) -------------------------------------------------------------------

func (b *MsgBackend) ChatNotify(ref ChatRef) (string, error) {
	m, err := b.app.ChatNotify(AppRef(ref))
	return m, Err(err)
}

func (b *MsgBackend) SetChatNotify(ref ChatRef, mode string) error {
	return Err(b.app.SetChatNotify(AppRef(ref), mode))
}

func (b *MsgBackend) ChatFollow(ref ChatRef, root string, on bool) error {
	return Err(b.app.ChatFollow(AppRef(ref), root, on))
}

func (b *MsgBackend) ChatFollowing(ref ChatRef) ([]string, error) {
	l, err := b.app.ChatFollowing(AppRef(ref))
	if err != nil {
		return nil, Err(err)
	}
	if l == nil {
		l = []string{}
	}
	return l, nil
}

func (b *MsgBackend) GroupVoice(groupID, channel string) ([]VoiceMemberDTO, error) {
	list, err := b.app.GroupVoice(groupID, channel)
	if err != nil {
		return nil, Err(err)
	}
	out := make([]VoiceMemberDTO, 0, len(list))
	for _, m := range list {
		out = append(out, VoiceMemberDTO{PeerID: m.Node, Muted: m.Muted, Camera: m.Camera, Stream: m.Stream})
	}
	return out, nil
}
