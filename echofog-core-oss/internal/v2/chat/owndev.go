package chat

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Copies for the other devices of one account (MULTIDEVICE-SPEC-1 step 4): what a device says to its own account (a
// copy of an outgoing message, a mark that something was read, a call that was answered here) is sealed for each other
// device of the account alone and goes to it over an open session or into the queue its card names, never into the
// mailbox of the account: the first device that fetched it would take what another one is meant to open. A device
// without a card is waited for until the term of the copy is over.

// OwnPeers is what the cards of the other devices of this account say (link.md, "cards").
type OwnPeers interface {
	// Peer is the keys letters to a device are sealed with and the queues it reads; false: it gave no card.
	Peer(device [32]byte) (*dht.Resolved, []MailTarget, bool)
	// Writer is the keys of a device that writes its first letter here, from the prekeys the letter carries.
	Writer(device [32]byte, prekeys []byte) (*dht.Resolved, bool)
	// Lost says that no queue of the card of the device took a letter: the card may be an old one.
	Lost(device [32]byte)
}

// ContactWirePrefix starts the wire that carries what a device knows of a contact (sync.md, "contacts"). Such records
// have room of their own in the outbox.
const ContactWirePrefix = "fogd1contact|"

// SendOwnLow is SendOwn for what another device can also get by itself (a copy of what came in): it takes the room of
// catch-up, so it never shuts out a copy of what was written here.
func (s *Service) SendOwnLow(m *chatpb.PersonalMessageProto, life time.Duration) int {
	return s.sendOwn(m, life, func(it *item) { it.Low = true })
}

// noCardPause is how long an item for a device without a card rests; a card ends the rest at once.
const noCardPause = time.Hour

// SendOwnWire queues the wire m for one device of this account, listed or just removed (it is told that it was).
func (s *Service) SendOwnWire(device [32]byte, m *chatpb.PersonalMessageProto, life time.Duration) error {
	if m == nil || m.GetMetadata() == "" || life <= 0 || device == s.cfg.Self.Device {
		return errors.New("chat: not a wire for another device of this account")
	}
	_, err := s.putTo(s.cfg.Self.Node, device, life, m, false, false, false)
	return err
}

// ForgetOwnDevices drops the kept list of the other devices: the account's list changed.
func (s *Service) ForgetOwnDevices() {
	s.mu.Lock()
	s.ownAt, s.ownDevs = time.Time{}, nil
	s.mu.Unlock()
}

// sendToOwn sends what is sealed for another device of this account: over an open session, otherwise into the queue of
// its card. What the queue took is done with: no receipt comes from an own device. behind: the letter that starts the
// session has not gone yet, and this one must not get there first.
func (s *Service) sendToOwn(ctx context.Context, it *item, device [32]byte, env []byte, queues []MailTarget, behind bool) {
	if behind {
		s.set(it, s.keepState(it), s.cfg.Now().Add(time.Second))
		return
	}
	if open, ok := s.cfg.Link.(OpenLink); ok {
		dctx, cancel, err := s.inTime(ctx, it)
		var status uint32
		if err == nil {
			status, err = open.DeliverOpen(dctx, device, env)
		}
		cancel()
		if s.sent(it, device, env, status, err) {
			return
		}
	}
	qm, ok := s.cfg.Mail.(QueueMail)
	if !ok {
		status, err := s.deliver(ctx, it, device, env)
		if !s.sent(it, device, env, status, err) {
			s.retry(it, StateWaiting)
		}
		return
	}
	for _, t := range live(queues, s.cfg.Now()) {
		dctx, cancel, err := s.inTime(ctx, it)
		if err == nil {
			err = s.dlDeposit(it, qm.DepositTo(dctx, t, env))
		}
		cancel()
		if err == nil {
			s.dlOut(it, "mailbox", "mailbox", "own-device-queue")
			s.set(it, StateDelivered, time.Time{})
			return
		}
		s.why(it, err.Error())
	}
	if s.cfg.OwnPeers != nil {
		s.cfg.OwnPeers.Lost(device)
	}
	s.retry(it, StateWaiting)
}

const (
	// maxOwnCopies is how many other devices are written to: the first version of the list is short.
	maxOwnCopies = 3
	// ownKeep is how long a list got from the directory is kept before it is asked for again.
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
	return s.sendOwn(m, life)
}

func (s *Service) sendOwn(m *chatpb.PersonalMessageProto, life time.Duration, mark ...func(*item)) int {
	if m == nil || m.GetMetadata() == "" || life <= 0 {
		return 0
	}
	if s.cfg.OwnCarry != nil {
		m = s.cfg.OwnCarry(m)
	}
	n := 0
	for _, dev := range s.otherDevices() {
		if _, err := s.putTo(s.cfg.Self.Node, dev, life, m, false, false, false, mark...); err == nil {
			n++
		} else {
			Journal(s.cfg.Log, "out", "state", "not-queued", "kind", "wire", "reason", "own-copy", "err", err)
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
	// the signed list of the node is at hand and is asked every time: nothing is queued for a device that has just left it
	if f := s.cfg.OwnDevices; f != nil {
		var out [][32]byte
		for _, d := range f() {
			if d != s.cfg.Self.Device && len(out) < maxOwnCopies {
				out = append(out, d)
			}
		}
		return out
	}
	now := s.cfg.Now()
	s.mu.Lock()
	if !s.ownAt.IsZero() && now.Sub(s.ownAt) < ownKeep && now.After(s.ownAt) {
		out := append([][32]byte(nil), s.ownDevs...)
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()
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
