package chat

// What comes in. A letter is opened, its text is written down before the ratchet moves, and only
// when the application took it is it remembered, receipted and acknowledged (services.md 4, 5). The
// text that was written down and not taken is handed over again: after a restart, or when the same
// letter comes once more.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

const (
	// pendingPrefix: pend:<hash of device and ID> -> the text of a letter the application has not
	// taken. The text goes when the application took it; one that was shown and still waits for its
	// copy goes after handedLife.
	pendingPrefix = "pend:"
	// receiptPrefix: rcpt:<hash> -> the account a remembered letter is receipted to, for as long as
	// the ID is remembered. A copy that comes again is receipted again.
	receiptPrefix = "rcpt:"
	// replayEvery is how often the letters the application did not take are offered again.
	replayEvery = time.Minute
	// handedLife is how long the text of a letter that was shown waits for the copy that moves the
	// ratchet.
	handedLife = 7 * 24 * time.Hour
)

// pendingLetter is the record under pendingPrefix.
type pendingLetter struct {
	Node   [32]byte `json:"node"`
	Device [32]byte `json:"device"`
	ID     [16]byte `json:"id"`
	Plain  []byte   `json:"plain"`
	At     int64    `json:"at"` // unix nanoseconds
	// Stored is when the letter lay down on the relay it was fetched from, unix seconds of that relay;
	// the time of receipt for one that came over a session; zero when neither is known.
	Stored int64 `json:"stored,omitempty"`
	// Saved: the ratchet state that opened the letter is on disk too.
	Saved bool `json:"saved,omitempty"`
	// Handed: the application took it, but the state may not be saved: the copy that comes again
	// moves the ratchet and is not shown.
	Handed bool `json:"handed,omitempty"`
}

// letter is an opened letter that has the place of its ID until done is called.
type letter struct {
	pendingLetter
	hash [32]byte
	pm   *chatpb.PersonalMessageProto
	done func()
	came []byte // the envelope, when it came with an introduction that held
	env  [32]byte
}

func pendingKey(h [32]byte) []byte { return []byte(pendingPrefix + hex.EncodeToString(h[:])) }
func receiptKey(h [32]byte) []byte { return []byte(receiptPrefix + hex.EncodeToString(h[:])) }

func (s *Service) pendingGet(h [32]byte) (pendingLetter, bool) {
	var p pendingLetter
	raw, err := s.cfg.Store.Get(pendingKey(h))
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return p, false
	}
	return p, true
}

func (s *Service) pendingPut(h [32]byte, p pendingLetter) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.cfg.Store.Put(pendingKey(h), raw)
}

// Receive handles one incoming envelope (from a DELIVER or from a mailbox) and returns the DELIVERED
// status. Every refusal is the same status 4: which check failed is not told (AD20).
func (s *Service) Receive(ctx context.Context, envelope []byte) uint32 {
	// a letter of a live session is as new as its arrival: the sender hands a call signal over only
	// within its time (call.go)
	status, _ := s.receive(dlVia(ctx, "direct"), envelope, s.cfg.Now().Unix())
	return status
}

// ReceiveItem handles an envelope taken from a mailbox queue and says whether the item may be
// acknowledged: true once the letter was taken or never can be, false when that failed for a reason
// that may pass (a lookup, the disk, the application), so that the relay keeps the item.
func (s *Service) ReceiveItem(ctx context.Context, envelope []byte) bool {
	if mine, ack := s.takeMember(ctx, envelope); mine {
		return ack
	}
	_, transient := s.receive(dlVia(ctx, "mailbox"), envelope, 0)
	return !transient
}

// ReceiveBatch is ReceiveItem for the envelopes of one fetch: all are opened first, and the call
// signals among them are handed over before the rest, which keep their order.
func (s *Service) ReceiveBatch(ctx context.Context, envelopes [][]byte) []bool {
	return s.ReceiveFetched(ctx, envelopes, nil)
}

// ReceiveFetched is ReceiveBatch with the time each envelope lay down on its relay (unix seconds of
// the relay; zero or missing: not known).
func (s *Service) ReceiveFetched(ctx context.Context, envelopes [][]byte, stored []uint64) []bool {
	ctx = dlVia(ctx, "mailbox")
	at := func(i int) int64 {
		if i < len(stored) {
			return int64(min(stored[i], 1<<62))
		}
		return 0
	}
	ack := make([]bool, len(envelopes))
	type opened struct {
		i int
		l *letter
	}
	var batch []opened
	var later []int // a copy of a letter that is being worked on, in this batch or elsewhere
	for i, e := range envelopes {
		if mine, taken := s.takeMember(ctx, e); mine {
			ack[i] = taken
			continue
		}
		l, _, transient, busy := s.open(ctx, e, false, at(i))
		switch {
		case busy:
			later = append(later, i)
		case l == nil:
			ack[i] = !transient
		default:
			batch = append(batch, opened{i, l})
		}
	}
	sort.SliceStable(batch, func(i, j int) bool { return batch[i].l.pm.GetCall() != nil && batch[j].l.pm.GetCall() == nil })
	for _, o := range batch {
		status, transient := s.finish(o.l)
		s.dlIn(ctx, o.l.Node[:], o.l.ID[:], status, transient)
		o.l.done()
		ack[o.i] = !transient
	}
	for _, i := range later {
		_, transient := s.receive(ctx, envelopes[i], at(i))
		ack[i] = !transient
	}
	return ack
}

func (s *Service) receive(ctx context.Context, envelope []byte, stored int64) (status uint32, transient bool) {
	l, status, transient, _ := s.open(ctx, envelope, true, stored)
	if l == nil {
		return status, transient
	}
	defer l.done()
	status, transient = s.finish(l)
	s.dlIn(ctx, l.Node[:], l.ID[:], status, transient)
	return status, transient
}

// open does everything up to handing a letter over: the result is the letter, or the status. With
// wait false, a letter somebody else is working on is reported busy.
func (s *Service) open(ctx context.Context, envelope []byte, wait bool, stored int64) (_ *letter, status uint32, transient, busy bool) {
	if len(envelope) > chatpb.MaxEnvelope {
		return nil, chatpb.StatusTooLarge, false, false
	}
	raw, err := s.cfg.Crypto.OpenEnvelope(s.cfg.Self.Node, envelope)
	if err != nil {
		s.dlIn(ctx, nil, nil, chatpb.StatusRefused, false) // not for us, or damaged
		return nil, chatpb.StatusRefused, false, false
	}
	in, err := chatpb.ParseInner(raw)
	if err != nil {
		return nil, chatpb.StatusRefused, false, false
	}
	senderKey, err1 := keys.Parse(in.Sender)
	deviceKey, err2 := keys.Parse(in.Device)
	if err1 != nil || err2 != nil {
		return nil, chatpb.StatusRefused, false, false
	}
	l := &letter{pendingLetter: pendingLetter{Node: senderKey.ID(), Device: deviceKey.ID(), At: s.cfg.Now().UnixNano(), Stored: stored}}
	copy(l.ID[:], in.Id)
	l.hash = seenHash(l.Device, in.Id)
	l.env = sha256.Sum256(envelope)
	keep := false
	// a letter that goes no further is written here, one that is handed over where that ends
	defer func() {
		if !keep && !busy {
			s.dlIn(ctx, l.Node[:], l.ID[:], status, transient)
		}
	}()

	// The copies of one letter come in one after the other: the one that waited finds it seen. Two at
	// once would both pass the check, and the ratchet opens only one of them.
	if !wait {
		var taken bool
		if l.done, taken = s.tryArrive(l.hash); taken {
			return nil, 0, false, true
		}
	} else if l.done = s.arriving(ctx, l.hash); l.done == nil {
		return nil, chatpb.StatusRefused, true, false
	}
	defer func() {
		if !keep {
			l.done()
		}
	}()
	if s.seenBefore(l.Device, in.Id) {
		_ = s.cfg.Store.Delete(pendingKey(l.hash))
		s.receiptAgain(l.hash, l.ID)
		return nil, chatpb.StatusDuplicate, false, false
	}

	// What another device of this account says of its addresses is no address of the account: its card is (owndev.go).
	ownLetter := l.Node == s.cfg.Self.Node && s.cfg.OwnPeers != nil
	if status, transient := s.introduceOthers(ownLetter, l.Node, in.Intro); status != chatpb.StatusOK {
		return nil, status, transient, false
	}
	// a removed device may still hold a ratchet with this one: nothing of it is taken, and so nothing is answered
	if s.cfg.Revoked != nil && s.cfg.Revoked(l.Node, l.Device) {
		return nil, chatpb.StatusRefused, false, false
	}

	old, have := s.pendingGet(l.hash)
	have = have && old.Node == l.Node
	var opened bool // the ratchet opened it: what fails from here on is the disk
	persist := func(_, _, plain []byte) error {
		opened = true
		if have {
			return nil // the text is on disk already
		}
		if _, err := chatpb.ParsePersonal(plain); err != nil {
			return nil // not a letter: there is nothing to keep
		}
		l.Plain = plain
		if err := s.pendingPut(l.hash, l.pendingLetter); err != nil {
			return err
		}
		return nil
	}
	plain, status, transient := s.decrypt(ctx, in, l, persist, have)
	switch {
	case opened && status != chatpb.StatusOK:
		// the text, or the session after it, did not get to the disk: the copy is needed
		return nil, chatpb.StatusRefused, true, false
	case have && !transient:
		// The text is on disk. The ratchet had to move if it had not; that it cannot again is as it
		// should be.
		l.pendingLetter = old
		l.Saved = true
	case status != chatpb.StatusOK:
		return nil, status, transient, false
	default:
		l.Plain, l.Saved = plain, true
	}
	if l.pm, err = chatpb.ParsePersonal(l.Plain); err != nil {
		return nil, chatpb.StatusRefused, false, false
	}
	if err := s.pendingPut(l.hash, l.pendingLetter); err != nil {
		return nil, chatpb.StatusRefused, true, false
	}
	// the letter opened: it is of this account, and so is what it says of its addresses
	if in.Intro != nil && !ownLetter {
		if status, _ := s.introduce(l.Node, in.Intro); status == chatpb.StatusOK {
			s.rememberIntro(envelope)
			l.came = envelope
		}
	}
	keep = true
	return l, chatpb.StatusOK, false, false
}

// introduceOthers is introduceKeys for a letter of somebody else.
func (s *Service) introduceOthers(own bool, node [32]byte, in *chatpb.Intro) (uint32, bool) {
	if own {
		return chatpb.StatusOK, false
	}
	return s.introduceKeys(node, in)
}

// introduce hands the intro of a letter to the directory, before anything else of the letter is
// checked: a stranger's first letter is verified against the keys it brings.
func (s *Service) introduce(node [32]byte, in *chatpb.Intro) (status uint32, transient bool) {
	o, ok := s.cfg.Dir.(Introducer)
	if in == nil || !ok {
		return chatpb.StatusOK, false
	}
	before := s.addressNow(node)
	status, transient = s.introduced(node, o.Offer(node, in))
	if status == chatpb.StatusOK && !bytes.Equal(before, s.addressNow(node)) {
		s.addressCame(node)
	}
	return status, transient
}

// introduceKeys takes the signed keys of an introduction, before its letter is opened.
func (s *Service) introduceKeys(node [32]byte, in *chatpb.Intro) (status uint32, transient bool) {
	o, ok := s.cfg.Dir.(interface {
		OfferKeys([32]byte, *chatpb.Intro) error
	})
	if in == nil || !ok {
		return chatpb.StatusOK, false
	}
	return s.introduced(node, o.OfferKeys(node, in))
}

// introduced is what follows an offer of an introduction of node.
func (s *Service) introduced(node [32]byte, err error) (status uint32, transient bool) {
	if err != nil {
		return chatpb.StatusRefused, !errors.Is(err, ErrBadIntro)
	}
	s.mu.Lock()
	delete(s.resolveCache, node) // an answer made before the introduction is out of date
	s.mu.Unlock()
	return chatpb.StatusOK, false
}

// decrypt opens the body of a letter with the session of its device, making the session for an
// init. With again set, the letter was opened before: a refusal says nothing about the sender.
func (s *Service) decrypt(ctx context.Context, in *chatpb.Inner, l *letter, persist chatcrypto.PersistFunc, again bool) (plain []byte, status uint32, transient bool) {
	node, device, id := l.Node, l.Device, l.ID
	refuse := func() ([]byte, uint32, bool) {
		if !again && l.Plain == nil { // a text that opened and was not saved is nobody's fault
			s.noteUnauthenticated(device, node, id)
			s.noteDesync(ctx, node, device, id)
		}
		return nil, chatpb.StatusRefused, false
	}
	if len(in.PqxdhInit) == 0 {
		// A ratchet message from a device we have no session with and one that fails to open get the
		// same answer: an envelope can be sealed by anybody, so a different answer would tell whether
		// this node talks to the device (AD20). None of these refusals is attributed to the device
		// named inside: that claim is not authenticated until a message from it opens (ЧМ-1). No
		// session and a session with a device that another account names are refused alike.
		if bound, ok := s.cfg.Crypto.Peer(device); !ok || bound != node {
			return refuse()
		}
		plain, err := s.cfg.Crypto.DecryptPersist(device, in.Id, in.Ratchet, persist)
		if err != nil {
			return refuse()
		}
		return plain, chatpb.StatusOK, false
	}
	// The answer is remembered per account and the incoming flow has a budget: repeated init
	// envelopes must not turn into repeated DHT searches that reveal whom the recipient is
	// interested in (ЧМ-2).
	var res *dht.Resolved
	var err error
	if node == s.cfg.Self.Node && s.cfg.OwnPeers != nil {
		var ok bool
		if res, ok = s.cfg.OwnPeers.Writer(device, in.GetIntro().GetPrekeys()); !ok {
			return nil, chatpb.StatusRefused, true
		}
	} else if node == s.cfg.Self.Node {
		// another device of this account: the directory answers for one device at a time, ask for the one that writes
		if !s.takeResolveSlot() {
			return nil, chatpb.StatusRefused, true
		}
		res, err = s.cfg.Dir.Resolve(WithDevice(ctx, device), node)
	} else {
		res, err = s.resolveForIncoming(ctx, node)
	}
	if err != nil {
		return nil, chatpb.StatusRefused, true
	}
	if res == nil || res.Devices == nil || res.Devices.NodeID != node {
		return nil, chatpb.StatusRefused, false
	}
	pk := prekeysOf(res, device)
	// an answer for an account names the keys of one device; what is kept may hold those of the one that writes
	if k, ok := s.cfg.Dir.(knownKeeper); pk == nil && ok {
		if mine, err := k.Known(WithDevice(ctx, device), node); err == nil && mine.Devices != nil && mine.Devices.NodeID == node {
			if pk = prekeysOf(mine, device); pk != nil {
				res = mine
			}
		}
	}
	if pk == nil {
		// The answer may be older than the device: an account restored on a new device writes at
		// once, before the directory knows it. A kept answer that is a moment old is not kept for
		// the rest of its minute: the next init looks again, within the window of lookups. Inits
		// that come together still share one lookup.
		s.markUnlisted(node)
		return nil, chatpb.StatusRefused, false
	}
	plain, err = s.cfg.Crypto.AcceptPersist(pk, res.Devices, in.Id, in.PqxdhInit, persist)
	switch {
	case errors.Is(err, chatcrypto.ErrDuplicate):
		return nil, chatpb.StatusDuplicate, false
	case err != nil:
		return refuse()
	}
	if bound, ok := s.cfg.Crypto.Peer(device); !ok || bound != node {
		return nil, chatpb.StatusRefused, false
	}
	s.invalidate(node) // what waits for this account was made for the old session
	return plain, chatpb.StatusOK, false
}

// knownKeeper is a Directory that can answer from what it keeps alone.
type knownKeeper interface {
	Known(ctx context.Context, account [32]byte) (*dht.Resolved, error)
}

// prekeysOf is the keys of the device in an answer, nil without them.
func prekeysOf(res *dht.Resolved, device [32]byte) *objects.Prekeys {
	for _, p := range res.Prekeys {
		if p != nil && p.DeviceID == device && p.VouchedBy(res.Devices) {
			return p
		}
	}
	return nil
}

// finish hands an opened letter to the application and, only when it was taken, remembers the ID,
// queues the receipt and forgets the text.
func (s *Service) finish(l *letter) (status uint32, transient bool) {
	if l.came != nil && s.cfg.Introducing != nil {
		s.cfg.Introducing(l.Node, l.came)
	}
	if !l.Handed {
		if err := s.dispatch(l.Node, l.Device, l.ID, l.pm, l.Stored, l.env); err != nil {
			return chatpb.StatusRefused, true
		}
	}
	s.taken(l)
	return chatpb.StatusOK, false
}

// taken is what follows a letter the application took, with the state of its ratchet saved.
func (s *Service) taken(l *letter) {
	// what another device of this account wrote is not confirmed: its sender sees the answer of the session
	confirm := confirmed(l.pm) && l.Node != s.cfg.Self.Node
	if confirm {
		_ = s.cfg.Store.PutTTL(receiptKey(l.hash), l.Node[:], seenFor+24*time.Hour)
	}
	s.rememberSeen(l.Device, l.ID[:])
	s.mu.Lock()
	s.wordLocked(l.Device)
	s.mu.Unlock()
	if confirm && !l.Handed {
		s.receipt(l.Node, l.ID)
	}
	_ = s.cfg.Store.Delete(pendingKey(l.hash))
}

// receipt tells the sender its letter arrived: the only confirmation for one that went through a
// mailbox.
func (s *Service) receipt(node [32]byte, id [16]byte) {
	s.dlConfirm(node, id)
	m := &chatpb.PersonalMessageProto{Control: &chatpb.Control{Kind: &chatpb.Control_Delivered{Delivered: &chatpb.Receipt{Ids: [][]byte{id[:]}}}}}
	_, _ = s.enqueue(node, m, false)
}

// receiptAgain answers a copy of a letter that was taken: the sender sends it again because the
// first receipt did not reach it.
func (s *Service) receiptAgain(h [32]byte, id [16]byte) {
	if v, err := s.cfg.Store.Get(receiptKey(h)); err == nil && len(v) == 32 {
		s.receipt([32]byte(v), id)
	}
}

// tryArrive is arriving that does not wait.
func (s *Service) tryArrive(h [32]byte) (done func(), taken bool) {
	s.mu.Lock()
	_, taken = s.incoming[h]
	s.mu.Unlock()
	if taken {
		return nil, true
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // whoever came in between is not waited for
	done = s.arriving(ctx, h)
	return done, done == nil
}

// replay hands over again the letters the application did not take: all of them at the first pass
// after a start, and what is left every replayEvery.
func (s *Service) replay(ctx context.Context) {
	if !s.replayMu.TryLock() {
		return
	}
	defer s.replayMu.Unlock()
	now := s.cfg.Now()
	if now.Before(s.replayAt) {
		return
	}
	s.replayAt = now.Add(replayEvery)
	var left []pendingLetter
	var old [][]byte // shown long ago, their copy never came: the text is not kept
	_ = s.scan(pendingPrefix, func(e store.Entry) {
		var p pendingLetter
		switch {
		case json.Unmarshal(e.Value, &p) != nil:
		case !p.Handed:
			left = append(left, p)
		case now.Sub(time.Unix(0, p.At)) > handedLife:
			old = append(old, append([]byte(nil), e.Key...))
		}
	})
	for _, k := range old {
		_ = s.cfg.Store.Delete(k)
	}
	sort.SliceStable(left, func(i, j int) bool { return left[i].At < left[j].At })
	for _, p := range left {
		if ctx.Err() != nil {
			return
		}
		s.offer(p)
	}
}

// offer hands one pending letter over, if nobody works on it.
func (s *Service) offer(p pendingLetter) {
	h := seenHash(p.Device, p.ID[:])
	done, taken := s.tryArrive(h)
	if taken {
		return
	}
	defer done()
	p, ok := s.pendingGet(h)
	if !ok || p.Handed {
		return
	}
	pm, err := chatpb.ParsePersonal(p.Plain)
	if err != nil || s.seenBefore(p.Device, p.ID[:]) {
		_ = s.cfg.Store.Delete(pendingKey(h))
		return
	}
	// no stamp: a call that is offered again from the kept text does not ring
	if s.dispatch(p.Node, p.Device, p.ID, pm, 0, [32]byte{}) != nil {
		return
	}
	l := &letter{pendingLetter: p, hash: h, pm: pm}
	if p.Saved {
		s.taken(l)
		return
	}
	// The process ended between the text and the state: the letter is taken once more when it comes,
	// to move the ratchet.
	l.Handed = true
	_ = s.pendingPut(h, l.pendingLetter)
	if confirmed(pm) {
		s.receipt(p.Node, p.ID)
	}
}
