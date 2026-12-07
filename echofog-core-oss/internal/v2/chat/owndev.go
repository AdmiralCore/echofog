package chat

import (
	"bytes"
	"context"
	"slices"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Copies for the other devices of one account (MULTIDEVICE-SPEC-1 step 4): what a device says to its own account (a
// copy of an outgoing message, a mark that something was read, a call that was answered here) is sealed for each other
// device of the account alone and goes to it over a session, never into the mailbox of the account: the first device
// that fetched it would take what another one is meant to open. A device that cannot be reached is waited for until
// the term of the copy is over.

const (
	// maxOwnCopies is how many other devices are written to: the first version of the list is short.
	maxOwnCopies = 3
	// ownKeep is how long the list of the other devices is kept before it is asked for again.
	ownKeep = 30 * time.Second
	// ownAsk bounds one such question.
	ownAsk = 3 * time.Second
)

type deviceKey struct{}

// WithDevice asks a directory for one device of the account only.
func WithDevice(ctx context.Context, dev [32]byte) context.Context {
	return context.WithValue(ctx, deviceKey{}, dev)
}

func deviceOf(ctx context.Context) ([32]byte, bool) {
	d, ok := ctx.Value(deviceKey{}).([32]byte)
	return d, ok
}

// pickPrekeysFor is pickPrekeys for one device; zero: the first usable one.
func pickPrekeysFor(res *dht.Resolved, only []byte) *objects.Prekeys {
	if len(only) != 32 {
		return pickPrekeys(res)
	}
	for _, p := range res.Prekeys {
		if p != nil && bytes.Equal(p.DeviceID[:], only) && p.VouchedBy(res.Devices) {
			return p
		}
	}
	return nil
}

// SendOwn queues m for the other devices of this account, each for itself, and says how many. m must be a wire (it
// carries metadata): it is no letter of a person. life is how long it is tried; what is not delivered by then is let go.
func (s *Service) SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int {
	if m == nil || m.GetMetadata() == "" || life <= 0 {
		return 0
	}
	n := 0
	for _, dev := range s.otherDevices() {
		if _, err := s.putTo(s.cfg.Self.Node, dev, life, m, false, false, false); err == nil {
			n++
		}
	}
	return n
}

// SendOwnTo is SendOwn for one device only; false when it is not another device of the signed list.
func (s *Service) SendOwnTo(dev [32]byte, m *chatpb.PersonalMessageProto, life time.Duration) bool {
	if m == nil || m.GetMetadata() == "" || life <= 0 || !slices.Contains(s.otherDevices(), dev) {
		return false
	}
	_, err := s.putTo(s.cfg.Self.Node, dev, life, m, false, false, false)
	return err == nil
}

// otherDevices are the devices of this account but this one, from the device list the directory knows.
func (s *Service) otherDevices() [][32]byte {
	now := s.cfg.Now()
	s.mu.Lock()
	if !s.ownAt.IsZero() && now.Sub(s.ownAt) < ownKeep && now.After(s.ownAt) {
		out := append([][32]byte(nil), s.ownDevs...)
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()
	if f := s.cfg.OwnDevices; f != nil {
		var out [][32]byte
		for _, d := range f() {
			if d != s.cfg.Self.Device && len(out) < maxOwnCopies {
				out = append(out, d)
			}
		}
		s.mu.Lock()
		s.ownAt, s.ownDevs = now, out
		s.mu.Unlock()
		return append([][32]byte(nil), out...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), ownAsk)
	defer cancel()
	var res *dht.Resolved
	var err error
	if k, ok := s.cfg.Dir.(knownResolver); ok {
		res, err = k.Known(ctx, s.cfg.Self.Node)
	} else {
		res, err = s.cfg.Dir.Resolve(ctx, s.cfg.Self.Node)
	}
	var out [][32]byte
	if err == nil && res != nil && res.Devices != nil && res.Devices.NodeID == s.cfg.Self.Node {
		for _, dv := range res.Devices.Devices() {
			k, kerr := keys.Parse(dv.GetKey())
			if kerr != nil || !res.Devices.Contains(k) || k.ID() == s.cfg.Self.Device {
				continue
			}
			if out = append(out, k.ID()); len(out) == maxOwnCopies {
				break
			}
		}
	}
	s.mu.Lock()
	s.ownAt, s.ownDevs = now, out
	s.mu.Unlock()
	return append([][32]byte(nil), out...)
}
