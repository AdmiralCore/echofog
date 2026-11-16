package whisper

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
)

// Errors of a press.
var (
	ErrBusy      = errors.New("whisper: a whisper is already going on")
	ErrNoSession = errors.New("whisper: cannot whisper now (no session the route allows)")
	ErrNotSeated = errors.New("whisper: the target is not seated in the call")
	ErrLimit     = errors.New("whisper: too soon or too long")
	ErrTarget    = errors.New("whisper: not a valid target")
)

// Net sends a whisper datagram on the path kind call_route allows (callnet.Transport.SendWhisper).
type Net interface {
	SendWhisper(to [32]byte, payload []byte) error
}

// Linker makes sure there is a session the route allows, or says there cannot be one now.
type Linker interface {
	Ensure(ctx context.Context, to [32]byte) error
}

// Gate is what the call layer does while a whisper is active: it keeps the room's microphone and its
// speaking indicator silent (vwhisper.md §7.1).
type Gate interface {
	SetWhispering(active bool)
}

// ServiceConfig wires a Service.
type ServiceConfig struct {
	Net    Net
	Link   Linker
	Gate   Gate
	CallID func() string
	Self   [32]byte
	Epoch  func() uint64
	Now    func() time.Time
	// Seated tells whether the target is still seated in the newest manifest.
	Seated func(peer [32]byte) bool
}

// Service is the whisperer's side: one whisper at a time.
type Service struct{}

// NewService returns a service.
func NewService(cfg ServiceConfig) *Service { return &Service{} }

// Press starts a whisper to target (whose announced whisper key is targetWK).
func (s *Service) Press(ctx context.Context, target [32]byte, targetWK []byte) error {
	return ErrNotImplemented
}

// Frame takes one Opus frame of the whisper microphone branch.
func (s *Service) Frame(opus []byte) {}

// Release ends the whisper: the end marker goes out, then the room's microphone returns.
func (s *Service) Release() {}

// Tick drives the offer repeats, the 60 s limit and the once-a-second seat check.
func (s *Service) Tick() {}

// Active tells whether a whisper is going on.
func (s *Service) Active() bool { return false }

// Policy is what decides whether a whisper may open a new session (vwhisper.md §5.1).
type Policy struct {
	Route     route.Route
	Proxy     bool
	Anonymous bool
}

// MayOpen: a new session is opened for a whisper only in auto/direct, with no proxy and no anonymous mode.
func (p Policy) MayOpen() bool { return true }

// Usable tells whether a live session has a path kind the route allows.
func Usable(r route.Route, l route.Link) bool { return true }

// PolicyLinker implements Linker over the call layer's own link facility.
type PolicyLinker struct {
	Links  func(to [32]byte) (route.Link, bool)
	Route  func() route.Route
	Policy func() Policy
	Dial   func(ctx context.Context, to [32]byte) error
}

// Ensure returns nil when a usable session exists or one could be opened where the policy allows.
func (l PolicyLinker) Ensure(ctx context.Context, to [32]byte) error { return nil }
