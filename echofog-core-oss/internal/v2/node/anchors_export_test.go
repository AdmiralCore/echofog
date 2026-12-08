package node

import (
	"context"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"net/netip"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mailbox"
)

// MailboxLimits are the limits of the node's mailbox relay.
var MailboxLimits = func(r *Runtime) mailbox.Limits { return r.mailSrv.Limits() }

// ListedAnchor is what the mailbox relay asks about a forwarding relay.
var ListedAnchor = func(r *Runtime, node [32]byte) bool { return r.listedAnchor(node) }

// ClientDialOpt is the dial options of the mailbox client.
var ClientDialOpt = func(r *Runtime, device [32]byte) DialOpt { return r.clientDialOpt(device) }

// SetAnchorDialHook lets a test choose the dial options of the address of a listed anchor.
var SetAnchorDialHook = func(r *Runtime, f func(BootstrapTarget) DialOpt) { r.anchorDialHook = f }

// AnchorPool are the anchors the node may choose now.
var AnchorPool = func(r *Runtime) []AnchorCandidate { return r.anchorPool(func() []AnchorCandidate { return nil })() }

// DialOwnAnchor reaches an anchor of the node as its receiver does, and lets the stream go.
var DialOwnAnchor = func(ctx context.Context, r *Runtime, device [32]byte) error {
	c, err := r.ownAnchorDialer().Dial(ctx, device)
	if err == nil {
		c.Close()
	}
	return err
}

// SetAnchorDialTerm shortens the term of a dial of an anchor of the node.
var SetAnchorDialTerm = func(r *Runtime, d time.Duration) { r.anchorDialTerm = d }

// SetDialTerm shortens the term of every dial of a session.
var SetDialTerm = func(r *Runtime, d time.Duration) { r.dialTerm = d }

// NoteFirstSession makes the node one that has had a session.
var NoteFirstSession = func(r *Runtime) { r.noteFirstSession() }

// MailBatch is how the letters of one answer reach the chat.
var MailBatch = mailBatch

// SetReachHooks gives an anchor the address it sees a prober at and the way it dials back.
var SetReachHooks = func(r *Runtime, remote netip.AddrPort, dial func(netip.AddrPort) DialOpt) {
	r.reachRemoteHook, r.reachDialHook = remote, dial
}

// SetReachSigner replaces the key an anchor signs its results with.
var SetReachSigner = func(r *Runtime, f func([]byte) ([]byte, error)) { r.reachSignHook = f }

// WatchesVolunteers says whether the node keeps a book of volunteers.
var WatchesVolunteers = func(r *Runtime) bool { return r.volunteerBook != nil }

// MailServer is the node's mailbox relay.
var MailServer = func(r *Runtime) *mailbox.Server { return r.mailSrv }

// VolunteerCandidateOf reads a volunteer's anchor out of a card.
var VolunteerCandidateOf = volunteerCandidate

// VolunteersFound are the volunteers among the cards of the node.
var VolunteersFound = func(r *Runtime) []AnchorCandidate { return r.volunteersFound() }

// AnchorPoolOf are the anchors the node may choose when these relays are configured.
var AnchorPoolOf = func(r *Runtime, ids ...[32]byte) []AnchorCandidate {
	return r.anchorPool(func() []AnchorCandidate {
		var out []AnchorCandidate
		for _, id := range ids {
			out = append(out, AnchorCandidate{ID: id})
		}
		return out
	})()
}

// SetAnchorLookup replaces the DHT as the place the card of an anchor is looked up.
var SetAnchorLookup = func(r *Runtime, f func(context.Context, [32]byte) ([]*objects.Card, error)) { r.anchorLookup = f }
