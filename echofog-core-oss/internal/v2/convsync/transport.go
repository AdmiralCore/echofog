package convsync

// How the events of a conversation reach the others. The engine appends, takes and keeps state; a transport only
// carries.

import (
	"context"
	"log/slog"

	"github.com/echofog/echofog-core/internal/services/convlog"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// SpaceTransport is one way the events of a conversation travel.
type SpaceTransport interface {
	// Publish sends an event this account appended to the others of the conversation.
	Publish(ctx context.Context, c convlog.Conv, raw []byte) error
	// FetchSince asks for what came after cursor and returns the cursor to ask with next. The events themselves come
	// to the engine's intake (Accept).
	FetchSince(ctx context.Context, c convlog.Conv, cursor []byte) (next []byte, err error)
	// Subscribe calls wake when there is something new to fetch, until cancel is called.
	Subscribe(ctx context.Context, c convlog.Conv, wake func()) (cancel func())
}

// publishBeside gives an event to the transports configured for the conversation beside the members' own. One that
// does not take it changes nothing: the members' comparison brings the event.
func (e *Engine) publishBeside(ctx context.Context, c convlog.Conv, raw []byte) {
	if e.cfg.Transports == nil {
		return
	}
	for _, t := range e.cfg.Transports(c) {
		if err := t.Publish(ctx, c, raw); err != nil {
			slog.Warn("convsync: a transport did not take an event", "err", err)
		}
	}
}

// p2p carries between the members themselves: over their sessions, into their queues, and by announcing.
type p2p struct{ e *Engine }

// Publish sends the event to all of the conversation, or to at most MaxFanout of a large group; the other members of
// it who are online are told that it exists, and ask for it (services.md §11.1).
func (t p2p) Publish(ctx context.Context, c convlog.Conv, raw []byte) error {
	e := t.e
	e.repeatNews(c, raw, true)
	members := e.recipients(c)
	pm := &chatpb.PersonalMessageProto{ConvEvent: raw}
	if c.Kind == convlog.KindGroup && e.cfg.Letters != nil && len(members) <= MailLimit {
		// those who are away get it into their queues; the others as without letters
		members = e.writeAway(c, members, pm)
	}
	if c.Kind != convlog.KindGroup || len(members) <= MeshLimit {
		return e.sendAll(ctx, members, pm)
	}
	to := e.pickLive(members, MaxFanout)
	err := e.sendAll(ctx, to, pm)
	skip := map[[32]byte]bool{}
	for _, pub := range to {
		skip[pub] = true
	}
	e.announce(c, raw, members, skip)
	return err
}

// FetchSince compares the logs with a few members. There is no cursor: what is missing the comparison finds.
func (t p2p) FetchSince(_ context.Context, c convlog.Conv, _ []byte) ([]byte, error) {
	t.e.SyncSpace(c)
	return nil, nil
}

// Subscribe does nothing: members push what is new.
func (p2p) Subscribe(context.Context, convlog.Conv, func()) func() { return func() {} }
