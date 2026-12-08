package node

import (
	"errors"
	"fmt"

	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// maxIngestCard bounds a card handed in from outside (a card is a few kilobytes).
const maxIngestCard = 64 << 10

// IngestPeerCard puts a card a contact sent into the card book (T11.7). The card is verified here
// (objects.VerifyCard against the runtime's clock); a card that does not verify is refused and the
// book does not change.
func (r *Runtime) IngestPeerCard(envelope []byte) error {
	if len(envelope) == 0 || len(envelope) > maxIngestCard {
		return errors.New("node: card of a wrong size")
	}
	c, err := objects.VerifyCard(envelope, r.clock.Now())
	if err != nil {
		return fmt.Errorf("node: card: %w", err)
	}
	if _, err := r.cardBook.Add(c); err != nil {
		return fmt.Errorf("node: card book: %w", err)
	}
	return nil
}

// anchorCard says whether a card is the public card of a server that keeps mail.
func anchorCard(card *objects.Card) bool {
	return card.Scope == objects.ScopePublic && card.Role() == objects.RoleServer && card.Body.GetFlags()&objects.FlagMailbox != 0
}

// keepAnchorCard puts into the card book the card a session with a server that keeps mail was dialed
// with. A node may know such a server only as its entry node, whose card came with that dial and is
// nowhere else: without it no letter can be sealed to its relay, and the account card cannot name it.
// Only a public card of a server: that of a volunteer reaches the book by the ways of volunteers.
func (r *Runtime) keepAnchorCard(est *session.Established, card *objects.Card) {
	if card == nil || est == nil || est.Role != session.RoleInitiator || !anchorCard(card) {
		return
	}
	r.keepMailboxCard(card)
}

// keepMailboxCard puts the verified card of an anchor into the card book and says whether it did.
func (r *Runtime) keepMailboxCard(card *objects.Card) bool {
	known := r.cardBook.Latest(card.DeviceID) != nil
	if _, err := r.cardBook.Add(card); err != nil {
		r.log.Debug("node: card of an anchor not kept", "err", err)
		return false
	}
	if !known {
		r.RetryChat(nil) // letters wait for this key
		r.retryLetters() // and so do the letters to members
	}
	return true
}
