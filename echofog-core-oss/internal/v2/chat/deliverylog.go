package chat

// The delivery journal: where a letter is and why it is not further. A line names things by short IDs
// only. Content, names, whole keys, addresses and the text of an error never get in: any of the last
// may hold what the journal must not.

import (
	"context"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

// ShortID is the start of an identifier, 8 hex digits: enough to follow one thing through a journal,
// not enough to name it to somebody who does not have it.
func ShortID(b []byte) string { return hex.EncodeToString(b[:min(len(b), 4)]) }

// Journal writes one line of the delivery journal, at Info. A nil log is slog.Default.
func Journal(log *slog.Logger, event string, attrs ...any) {
	if log == nil {
		log = slog.Default()
	}
	log.Info("delivery: "+event, attrs...)
}

// ErrorClass names an error for the journal in a word of our own.
func ErrorClass(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrNoMailbox):
		return "no-queue"
	case errors.Is(err, mailbox.ErrTooLarge):
		return "too-large"
	case errors.Is(err, ErrNotConnected):
		return "no-session"
	case errors.Is(err, ErrKeyMismatch):
		return "key-mismatch"
	case errors.Is(err, ErrOutboxFull):
		return "outbox-full"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "stopped"
	case errors.Is(err, ErrSingleHopHeld): // before what the forwarders said
		return "single-hop-mail"
	case errors.Is(err, mailbox.ErrRefused):
		return "refused-by-anchor"
	case errors.Is(err, ErrQueueFull):
		return "quota"
	case errors.Is(err, ErrAnchorUnknown):
		return "anchor-unknown"
	case errors.Is(err, ErrNoRelays):
		return "no-relays"
	case errors.Is(err, mailbox.ErrUnknownQueue), errors.Is(err, ErrNoQueue):
		return "unknown-queue"
	case errors.Is(err, mailbox.ErrPowInvalid):
		return "bad-pow"
	case errors.Is(err, mailbox.ErrNoAnswer), errors.Is(err, ErrNoAnswer):
		return "no-answer"
	case errors.Is(err, ErrRelayDial):
		return "dial"
	}
	return "error"
}

// heldBy is the failure of the forwarders behind a held letter; another error is itself.
func heldBy(err error) error {
	if both, ok := err.(interface{ Unwrap() []error }); ok && errors.Is(err, ErrSingleHopHeld) {
		if list := both.Unwrap(); len(list) == 2 {
			return list[1]
		}
	}
	return err
}

// depositCauses says in words of our own what stands behind a class of a refused deposit.
var depositCauses = map[string]string{
	"single-hop-mail":   "waiting for a relay that forwards",
	"anchor-unknown":    "no key of the mailbox relay",
	"no-relays":         "no session with a relay that forwards",
	"dial":              "no way to the relay",
	"refused-by-anchor": "the relay refused it",
	"quota":             "the queue or the relay takes no more for now",
	"unknown-queue":     "the relay does not know the queue",
}

func statusName(status uint32) string {
	switch status {
	case chatpb.StatusOK:
		return "ok"
	case chatpb.StatusDuplicate:
		return "duplicate"
	case chatpb.StatusNoSession:
		return "no-session"
	case chatpb.StatusTooLarge:
		return "too-large"
	case chatpb.StatusRefused:
		return "refused"
	}
	return "unknown"
}

// dlOut writes a line about an outgoing item. It reads only what of the item never changes.
func (s *Service) dlOut(it *item, state, path, reason string, more ...any) {
	kind := "message"
	switch {
	case it.Wire:
		kind = "wire"
	case it.Receipt:
		kind = "receipt"
	case it.Control:
		kind = "control"
	}
	if !s.worthSaying(it, state, path, reason) {
		return
	}
	attrs := []any{"state", state, "msg", ShortID(it.ID[:]), "to", ShortID(it.To[:]), "kind", kind}
	if path != "" {
		attrs = append(attrs, "path", path)
	}
	if reason != "" {
		attrs = append(attrs, "reason", reason)
	}
	Journal(s.cfg.Log, "out", append(attrs, more...)...)
}

// dlState writes a change of state of an item.
func (s *Service) dlState(it *item, st State) {
	switch st {
	case StateWaiting:
		s.dlOut(it, "waiting", "", "")
	case StateMailbox:
		s.dlOut(it, "mailbox", "mailbox", "")
	case StateDelivered:
		s.dlOut(it, "delivered", "", "")
	}
}

// fail gives an item up, and writes why: only the caller knows it.
func (s *Service) fail(it *item, reason string) {
	s.mu.Lock()
	was := it.State
	s.mu.Unlock()
	s.set(it, StateFailed, time.Time{})
	if was != StateFailed {
		s.dlOut(it, "failed", "", reason)
	}
}

// dlDeposit writes a mailbox that did not take an item, and returns err as it is.
func (s *Service) dlDeposit(it *item, err error) error {
	if err != nil {
		class := ErrorClass(err)
		var more []any
		if why := depositCauses[class]; why != "" {
			more = []any{"why", why}
		}
		last := heldBy(err)
		if last != err {
			more = append(more, "forwarder", ErrorClass(last)) // what the forwarders answered
		}
		if ErrorClass(last) == "dial" {
			more = append(more, "cause", relayCause(last))
		}
		s.dlOut(it, "deposit-refused", "mailbox", class, more...)
	}
	return err
}

// dlConfirm writes that the message id from node is being confirmed to it.
func (s *Service) dlConfirm(node [32]byte, id [16]byte) {
	Journal(s.cfg.Log, "in", "state", "confirming", "msg", ShortID(id[:]), "from", ShortID(node[:]))
}

type dlPathKey struct{}

// dlVia marks the way an envelope came in by.
func dlVia(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, dlPathKey{}, path)
}

// dlIn writes what became of an envelope that came in; msg and from are what it names, authenticated
// only when it opened.
func (s *Service) dlIn(ctx context.Context, from, id []byte, status uint32, transient bool) {
	path, _ := ctx.Value(dlPathKey{}).(string)
	state := "refused"
	if status == chatpb.StatusOK {
		state = "opened"
	} else if status == chatpb.StatusDuplicate {
		state = "duplicate"
	}
	attrs := []any{"state", state, "path", path}
	if id != nil {
		attrs = append(attrs, "msg", ShortID(id), "from", ShortID(from))
	}
	if state == "refused" {
		attrs = append(attrs, "reason", statusName(status), "later", transient)
	}
	Journal(s.cfg.Log, "in", attrs...)
}
