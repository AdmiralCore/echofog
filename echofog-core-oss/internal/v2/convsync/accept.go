package convsync

import (
	"context"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// Origin says who brought an event.
type Origin struct {
	// Peer is the node of the member who sent it; nil: no member did (another device of this account, or a
	// distributor of a space). Nobody is then asked for anything and nothing is passed on.
	Peer *[32]byte
	// History: it is part of a catch-up, not news.
	History bool
}

// What a distributor may hand over of one conversation: EventBurst of a member is too little for a catch-up.
const (
	distributorBurst = 2000
	distributorRate  = 200
)

// Accept takes an event of c, whoever brought it. fresh is false for one already held. ErrBusy: too many at once,
// the event is to come again; convlog.ErrStore: it could not be written down; any other error is the log refusing it.
// The caller says which conversation it is.
func (e *Engine) Accept(ctx context.Context, o Origin, c convlog.Conv, raw []byte) (fresh bool, err error) {
	if o.Peer != nil {
		if !e.limit.AllowAt(*o.Peer, 1, e.now()) {
			return false, ErrBusy
		}
	} else if !e.distributed.AllowAt(c.ID, 1, e.now()) {
		return false, ErrBusy
	}
	return e.accept(ctx, o, c, raw)
}

// accept is Accept for a caller that has applied its own limit.
func (e *Engine) accept(ctx context.Context, o Origin, c convlog.Conv, raw []byte) (bool, error) {
	var pub [32]byte
	member := o.Peer != nil
	if member {
		var ok bool
		if pub, ok = e.pubOf(ctx, *o.Peer); !ok {
			return false, nil
		}
	}
	ingest := e.log.Ingest
	if o.History {
		ingest = e.log.IngestHistory
	}
	_, fresh, err := ingest(c, raw)
	if member && c.Kind == convlog.KindGroup && err == nil {
		e.exchanged(c, pub) // any letter of a member ends the waiting for its answer
	}
	switch {
	case member && (errors.Is(err, convlog.ErrNotParticipant) || errors.Is(err, convlog.ErrForbidden)):
		// not taken as it came: what allows it may not have reached us yet; ask the sender
		if c.Kind != convlog.KindGroup {
			e.askSync(ctx, *o.Peer, c, nil)
		} else if e.banned(c, pub) {
			// a banned account is told nothing, and not asked: the question names what we hold
		} else if undo, ok := e.mayAsk(c, pub, false); ok {
			e.askSync(ctx, *o.Peer, c, undo)
		}
	case err == nil && fresh && c.Kind == convlog.KindGroup:
		if !o.History {
			e.markActive(c)
		}
		if member {
			// taken from a push: what a comparison brings, as after an announcement, does not come here
			e.repeatNews(c, raw, false)
			e.passOn(ctx, c, *o.Peer, raw)
		}
	}
	return fresh, err
}
