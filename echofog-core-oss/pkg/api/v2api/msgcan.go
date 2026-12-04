package v2api

import (
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// What I may do with a message: the window's menu offers an action only where Can says so. The log
// holds every event to the author's rights when it applies it; this is the same reading beforehand.

// msgCan is what the rights r allow with m.
func msgCan(m convlog.Message, r convlog.Rights) convlog.MsgCan {
	live := !m.Deleted
	return convlog.MsgCan{
		Edit:   live && m.Mine && m.Kind == "text" && r.Member,
		Delete: live && (m.Mine && r.Member || r.Moderate),
		Pin:    live && m.Thread == "" && r.Pin,
		React:  live && r.React,
		Reply:  live && r.Send,
	}
}

// chatRights is what I may do in a channel of a chat now: nothing in a chat that takes no writing
// (a stranger's or a blocked contact's, a group that has not let me in or is closed).
func (b *MsgBackend) chatRights(ref app.ChatRef, channel string) convlog.Rights {
	switch ref.Kind {
	case app.KindDM:
		if b.app.DMWritable(ref.ID) {
			return convlog.DMRights
		}
	case app.KindGroup:
		info, err := b.app.GroupInfoOf(ref.ID)
		if err != nil || info.Closed || info.Pending {
			break
		}
		if r, err := b.app.GroupRights(ref.ID, channel); err == nil {
			return r
		}
	}
	return convlog.Rights{}
}

// fillCan sets Can on the messages of one chat, asking for the rights of a channel once.
func (b *MsgBackend) fillCan(ref app.ChatRef, msgs []ChatMessage) []ChatMessage {
	seen := map[string]convlog.Rights{}
	for i := range msgs {
		r, ok := seen[msgs[i].Channel]
		if !ok {
			r = b.chatRights(ref, msgs[i].Channel)
			seen[msgs[i].Channel] = r
		}
		msgs[i].Can = msgCan(msgs[i], r)
	}
	return msgs
}

// one is a message of a chat as the window gets it: people named by node ID, Can filled in.
func (b *MsgBackend) one(ref app.ChatRef, m convlog.Message) ChatMessage {
	return b.fillCan(ref, []ChatMessage{b.names().msg(m)})[0]
}
