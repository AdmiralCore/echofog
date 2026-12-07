package app

// The calls of the App: the Ring over its chat, and what the rest of the node tells it.

import (
	"context"
	"encoding/hex"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// callChat is a Chat that sends call signals and asks an account for its address.
type callChat interface {
	SendCall(to [32]byte, c *chatpb.CallSignal) ([16]byte, error)
	AskAddress(ctx context.Context, to [32]byte)
}

func (a *App) newRing() *Ring {
	cc, ok := a.cfg.Chat.(callChat)
	if !ok {
		return nil
	}
	cfg := RingConfig{
		Send:    func(to [32]byte, c *chatpb.CallSignal) error { _, err := cc.SendCall(to, c); return err },
		Mutual:  a.IsContact,
		Blocked: a.IsBlocked,
		Known:   a.contactOK,
		ByLink:  func(n [32]byte) bool { return a.byLink(hex.EncodeToString(n[:])) },
	}
	cfg.Answered = a.sayAnswered
	cfg.Rang = a.sayRinging
	cfg.Coordinator = a.cfg.Self
	if b, err := hex.DecodeString(a.callPeer().String()); err == nil && len(b) == 32 {
		cfg.Coordinator = [32]byte(b)
	}
	if a.cfg.Clock != nil {
		cfg.Now = a.cfg.Clock.Now
	}
	return NewRing(cfg)
}

// Ring keeps the one-to-one calls of this node; nil when its chat cannot send call signals.
func (a *App) Ring() *Ring { return a.ring }

// OnCallSignal takes a call signal of an authenticated sender. stored is when the letter lay down on
// the relay it came from, zero when that is not known.
func (a *App) OnCallSignal(from [32]byte, s *chatpb.CallSignal, stored time.Time) {
	a.OnCallSignalFrom(from, [32]byte{}, s, stored)
}

// OnCallSignalFrom is OnCallSignal with the device that sent it.
func (a *App) OnCallSignalFrom(from, device [32]byte, s *chatpb.CallSignal, stored time.Time) {
	if a.ring != nil {
		a.ring.HandleFrom(from, device, s, stored)
	}
}

// OnMeetStale asks a contact that was not found by its meeting secret for its current address: the
// answer brings a new secret.
func (a *App) OnMeetStale(node [32]byte) {
	if cc, ok := a.cfg.Chat.(callChat); ok && a.IsContact(node) {
		cc.AskAddress(context.Background(), node)
	}
}
