package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/v2api"
)

// Notifications of messages: what the event says of the chat, and what the user does from the
// notification without opening the window (PHONE-NOTIFY-REPLY-1).

// maxNoticeText is how much of a message a notification may hold, in characters.
const maxNoticeText = 300

// noticeOfMessage adds to a signal which chat it is about, as a flat object: chatKind, chat, channel,
// thread and msg are for the host's own actions and are never shown. name, author and text are there
// only when the user chose them (App.NoticeShowText). A stranger's request stays as it is: it has no
// actions.
func noticeOfMessage(signal string, c app.ConvChange, m convlog.Message, r newsRules) string {
	if signal == newRequestEvent {
		return signal
	}
	var extra strings.Builder
	field := func(key, value string) {
		if value == "" {
			return
		}
		b, _ := json.Marshal(value) // a string always marshals
		extra.WriteString(`,"` + key + `":`)
		extra.Write(b)
	}
	field("chatKind", c.Ref.Kind)
	field("chat", c.Ref.ID)
	field("channel", m.Channel)
	field("thread", m.Thread)
	field("msg", m.ID)
	if r.show != nil && r.show() {
		// contact, authorContact and album say that the name or the text is the core's own label, with its number: the
		// host says it in the language of the phone
		field("name", c.Conversation.Name)
		field("contact", app.UnnamedContact(c.Conversation.Name))
		if c.Ref.Kind == app.KindGroup && r.who != nil {
			author := r.who(m.Author)
			field("author", author)
			field("authorContact", app.UnnamedContact(author))
		}
		if n := app.CaptionlessAlbum(m.Metadata); n > 0 && !m.Edited {
			field("album", strconv.Itoa(n))
		}
		text := []rune(m.Text)
		if len(text) > maxNoticeText {
			text = text[:maxNoticeText]
		}
		field("text", string(text))
	}
	return strings.TrimSuffix(signal, "}") + extra.String() + "}"
}

// UnnamedContact is the ID inside the name of a contact nobody has named yet, "" for any other name.
func UnnamedContact(name string) string { return app.UnnamedContact(name) }

// authorName names the author of a message in a space: the user's own name for the contact, else the
// start of the node ID.
func authorName(contacts func() ([]app.Contact, error), nodeOf func(string) (string, bool)) func(string) string {
	return func(peer string) string {
		node, ok := nodeOf(peer)
		if !ok {
			node = peer
		}
		if list, err := contacts(); err == nil {
			for _, c := range list {
				if c.Node == node && c.Alias != "" {
					return c.Alias
				}
			}
		}
		return node[:min(len(node), 8)]
	}
}

// noticeActions is the part of the chat backend the actions of a notification use; a test puts a fake in.
type noticeActions interface {
	ChatSend(v2api.ChatRef, v2api.SendRequest) (v2api.ChatMessage, error)
	ChatMarkRead(v2api.ChatRef, string) error
}

var actionsOf = func(i *instance) noticeActions { return i.msgs }

var errNoReply = errors.New("mobile: nothing to send")

// NotifyReply writes text into the chat of a notification, as the window does. thread is the thread the
// message was in ("" none). It returns once the message is written down; a node that is suspended stays
// awake a moment so that it leaves.
func NotifyReply(chatKind, chat, channel, thread, text string) error {
	if strings.TrimSpace(text) == "" {
		return errNoReply
	}
	return fromNotification(func(a noticeActions) error {
		_, err := a.ChatSend(v2api.ChatRef{Kind: chatKind, ID: chat, Channel: channel}, v2api.SendRequest{Text: text, Thread: thread})
		return err
	})
}

// NotifyMarkRead marks the chat of a notification read up to msg, as the window does: in a chat of two
// the other side gets the read receipt, when receipts are on.
func NotifyMarkRead(chatKind, chat, channel, msg string) error {
	return fromNotification(func(a noticeActions) error {
		return a.ChatMarkRead(v2api.ChatRef{Kind: chatKind, ID: chat, Channel: channel}, msg)
	})
}

func fromNotification(act func(noticeActions) error) error {
	inst, release, err := use()
	if err != nil {
		return err
	}
	defer release()
	if err := inst.countFetch(1); err != nil {
		return err
	}
	defer func() { _ = inst.countFetch(-1) }()
	asleep := inst.wantsSuspended()
	if asleep { // the mailbox is behind a session, and a suspended node holds none
		ctx, cancel := context.WithTimeout(context.Background(), fetchDefault/2)
		inst.keeper.DialAndWait(ctx)
		cancel()
	}
	if err := act(actionsOf(inst)); err != nil {
		return err
	}
	if asleep {
		time.Sleep(fetchSettle)
	}
	return nil
}
