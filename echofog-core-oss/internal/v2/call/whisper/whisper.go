// Package whisper is the whisper of a voice room (docs/protocol/v2/vwhisper.md): audio that one member
// of a call sends to one other member, sealed with a pair key that only the two hold, on the end-to-end
// session between their devices and never through the call's tree. This file is the red-commit stub:
// signatures only, no behaviour.
package whisper

import (
	"crypto/ecdh"
	"errors"
	"time"
)

// Wire sizes (vwhisper.md §5).
const (
	DatagramLen = 150
	KindOffer   = 1
	KindUnit    = 2
	MaxOpus     = 120
	EndMarker   = 0xFF
	MaxDuration = 60 * time.Second
)

// ErrNotImplemented marks the red-commit stubs.
var ErrNotImplemented = errors.New("whisper: not implemented")

// Params starts one whisper.
type Params struct {
	CallID    string
	Whisperer [32]byte
	Target    [32]byte
	TargetWK  []byte
	Epoch     uint64
	Now       time.Time
}

// Sender is the whisperer's side of one whisper.
type Sender struct{}

// NewSender draws a pair key and seals it to the target's whisper key.
func NewSender(p Params) (*Sender, error) { return nil, ErrNotImplemented }

// WID is the id of this whisper.
func (s *Sender) WID() [8]byte { return [8]byte{} }

// Offer is the 150-byte offer datagram; the same bytes every time.
func (s *Sender) Offer() []byte { return nil }

// Frame seals one Opus frame (0..120 bytes) into a 150-byte unit.
func (s *Sender) Frame(opus []byte) ([]byte, error) { return nil, ErrNotImplemented }

// End is the authenticated end marker unit.
func (s *Sender) End() []byte { return nil }

// Wipe zeroes the keys.
func (s *Sender) Wipe() {}

// NewWhisperKey makes the per-call whisper key a node announces as `wk`.
func NewWhisperKey() (*ecdh.PrivateKey, error) { return nil, ErrNotImplemented }

// EndReason says why a whisper ended on the receiving side.
type EndReason int

const (
	EndMarkerSeen EndReason = iota + 1
	EndSilence
	EndLimit
	EndForced
)

// Event is a whisper starting or ending on the receiving side.
type Event struct {
	From   [32]byte
	WID    [8]byte
	Reason EndReason
}

// Config wires a Receiver.
type Config struct {
	Self    [32]byte
	CallID  func() string
	Key     func() *ecdh.PrivateKey
	Epoch   func() uint64
	Now     func() time.Time
	Admit   func(peer [32]byte) bool
	OnStart func(Event)
	OnFrame func(from [32]byte, wid [8]byte, opus []byte)
	OnEnd   func(Event)
}

// Stats counts what a Receiver dropped.
type Stats struct {
	Accepted, DroppedShape, DroppedAdmit, DroppedRate, DroppedLimit, DroppedBad, DroppedKnown uint64
	Active, Seen                                                                              int
}

// Receiver is the target's side: it is the judge of every limit.
type Receiver struct{}

// NewReceiver returns a receiver.
func NewReceiver(cfg Config) *Receiver { return &Receiver{} }

// Handle takes one CALL_WHISPER datagram from the session peer.
func (r *Receiver) Handle(peer [32]byte, payload []byte) {}

// Tick ends whispers by silence or by the time limit and forgets old state.
func (r *Receiver) Tick() {}

// EndFrom ends every whisper of a peer (it left, was removed, or the switch went off).
func (r *Receiver) EndFrom(peer [32]byte) {}

// EndAll ends every whisper and wipes the state.
func (r *Receiver) EndAll() {}

// Stats returns the counters.
func (r *Receiver) Stats() Stats { return Stats{} }

// sealPlain seals a raw 121-byte plaintext as the next unit (tests build malformed units with it).
func (s *Sender) sealPlain(plain []byte) []byte { return nil }
