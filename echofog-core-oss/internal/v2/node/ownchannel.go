package node

// The channel between the devices of one account (MULTIDEVICE-OWN-CHANNEL, link.md "cards"). They share the node ID and
// a device that only reads is in no directory, so each gives the others a card (devlink.DeviceCard) with its own queue
// and prekeys. What goes to an own device is sealed by its card and put into that queue.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	// ownDevNamespace is the store namespace of the cards: the others' and what was given to whom.
	ownDevNamespace = "v2/owndev"
	// OwnDevicesNamespace and OwnCardSeedKey are where the host of a linked profile puts the card of the main device
	// that came in the package, for the first start.
	OwnDevicesNamespace = ownDevNamespace
	OwnCardSeedKey      = "seed"
	// ownQueueSlot names the queue the other devices write into; no space has such a name. It is a slot of the
	// space kind because such a queue is renewed for as long as it is open.
	ownQueueSlot = "own-devices"
	// ownWireLife is how long a card or a list is tried.
	ownWireLife = 30 * 24 * time.Hour
	// ownDevicesTick is how often it is looked whether a device is owed a newer card.
	ownDevicesTick = 5 * time.Second
	// ownCardRenew is how often a card is made anew though nothing in it changed: what it says runs out.
	ownCardRenew = 7 * 24 * time.Hour
	// ownCardStale is the age past which a card of another device is looked for in the directory.
	ownCardStale = ownCardRenew + 24*time.Hour
	// ownRecordLife is how long the record of this device lasts in the directory.
	ownRecordLife = 29 * 24 * time.Hour
	// ownAskDirectory bounds one such look.
	ownAskDirectory = 20 * time.Second
)

// ownLookupPause is the rest between two looks for the card of one device.
var ownLookupPause = 10 * time.Minute

// ownDirectory is where the record of a device is left for the others when no queue reaches them (the DHT).
type ownDirectory interface {
	Publish(record []byte) error
	Get(ctx context.Context, label string, signer [32]byte) (*objects.Envelope, error)
}

var (
	// ErrStrangeCard is a card of a device the account's list does not name (or of this device itself).
	ErrStrangeCard = errors.New("node: a card of a device that is not of this account")
	// ErrOldCard is a card no newer than the one kept.
	ErrOldCard = errors.New("node: the card is not newer than the one kept")
)

type ownChannel struct {
	mu        sync.Mutex
	published map[string]bool        // number of the card and device key: the record is in the directory
	asked     map[[32]byte]time.Time // when the card of a device was last looked for
	lost      map[[32]byte]bool      // a letter found no queue of the card
	fetched   map[[32]byte]string    // envelope hash -> the own queue it lay in
	dir       ownDirectory           // tests; nil: the DHT
	asListed  bool                   // tests: leave records as a node with a listener does

	contacts     sync.Mutex // orders what is shared of contacts against what is taken (owncontacts.go)
	contactWires atomic.Int64
}

// keptCard is the card of another device with the list that named it when it came: a removed device is still written
// to once, to be told, and its letter is sealed by the list it knows itself in.
type keptCard struct {
	Card []byte `json:"card"`
	List []byte `json:"list"`
}

type myOwnCard struct {
	Mark    []byte            `json:"mark"`
	Seq     uint64            `json:"seq"`
	Card    []byte            `json:"card"`
	At      int64             `json:"at"`
	Records map[string][]byte `json:"records"` // the card for the directory, one per device it is for, byte for byte over restarts
}

func cardKey(dev [32]byte) []byte { return []byte("card:" + hex.EncodeToString(dev[:])) }
func sentKey(dev [32]byte) []byte { return []byte("sent:" + hex.EncodeToString(dev[:])) }

// passedKey marks what the main device passed on to the device to of the card of the device of.
func passedKey(to, of [32]byte) []byte {
	return []byte("passed:" + hex.EncodeToString(to[:]) + ":" + hex.EncodeToString(of[:]))
}

func (r *Runtime) ownKV() KV {
	if r.cfg.Store == nil {
		return nil
	}
	return r.cfg.Store.Store(ownDevNamespace)
}

var errNoOwnList = errors.New("node: the account's device list is not known yet")

// ownDeviceList is the accepted list of the account, expired or not.
func (r *Runtime) ownDeviceList() (*objects.DeviceList, error) {
	dl, err := r.accountList()
	if err == nil && dl == nil {
		err = errNoOwnList
	}
	return dl, err
}

// ownSlot names the queue the other devices write into now. Every removal and takeover gives it a new name: a removed
// device knew the queues that were there before.
func (r *Runtime) ownSlot() string {
	var reset uint64
	if dl, err := r.accountList(); err == nil && dl != nil {
		reset = dl.ResetSeq()
	}
	m, err := readMembership(r.publishKV())
	if err != nil || len(m.Revoked) == 0 && reset == 0 {
		return ownQueueSlot
	}
	return fmt.Sprintf("%s.%d.%d", ownQueueSlot, len(m.Revoked), reset)
}

// turnOwnSlot opens the queue of the present name and lets the earlier ones be read while what was sent to them lives.
func (r *Runtime) turnOwnSlot(recv *mailbox.Receiver, kv KV) (string, error) {
	slot := r.ownSlot()
	if len(recv.Current(mailbox.RoleSpace, slot)) == 0 {
		if err := recv.Open(mailbox.Slot{Role: mailbox.RoleSpace, Name: slot}); err != nil {
			return "", err
		}
	}
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	slots := map[string]int64{} // name -> when it stopped being the present one; 0: it is
	if raw, err := kv.Get([]byte("slots")); err == nil {
		_ = json.Unmarshal(raw, &slots)
	}
	now := r.clock.Now()
	changed := false
	if at, ok := slots[slot]; !ok || at != 0 {
		slots[slot], changed = 0, true
	}
	for name, at := range slots {
		switch {
		case name == slot:
		case at == 0:
			slots[name], changed = now.Unix(), true
		case now.Sub(time.Unix(at, 0)) > ownWireLife:
			if err := recv.CloseSlot(mailbox.RoleSpace, name); err == nil {
				delete(slots, name)
				changed = true
			}
		}
	}
	if !changed {
		return slot, nil
	}
	raw, err := json.Marshal(slots)
	if err != nil {
		return "", err
	}
	return slot, kv.Put([]byte("slots"), raw)
}

// maxOwnFetched bounds the letters of the own queues whose queue is remembered.
const maxOwnFetched = 256

// ownFetched remembers which own queue a letter lay in.
func (r *Runtime) ownFetched(role mailbox.QueueRole, name string, blob []byte) {
	if role != mailbox.RoleSpace || !strings.HasPrefix(name, ownQueueSlot) {
		return
	}
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	if r.own.fetched == nil || len(r.own.fetched) >= maxOwnFetched {
		r.own.fetched = map[[32]byte]string{}
	}
	r.own.fetched[sha256.Sum256(blob)] = name
}

// fromEarlierQueue says the letter lay in an own queue that is not the present one: copies are read from it still,
// device lists are not.
func (r *Runtime) fromEarlierQueue(envelope [32]byte) bool {
	r.own.mu.Lock()
	name, ok := r.own.fetched[envelope]
	r.own.mu.Unlock()
	return ok && name != r.ownSlot()
}

// ownCard is the card of this device: the kept one while it says the same, otherwise one with a higher seq.
// ErrNoCard: there is no queue yet; wait: a queue asked for just now is waited for, a few seconds at most.
func (r *Runtime) ownCard(wait bool) ([]byte, uint64, error) {
	recv, kv := r.mailReceiver(), r.ownKV()
	if recv == nil || kv == nil {
		return nil, 0, ErrNoCard
	}
	slot, err := r.turnOwnSlot(recv, kv)
	if err != nil {
		return nil, 0, err
	}
	_, prekeys, anchors, list, err := r.cardParts()
	if err != nil {
		return nil, 0, err
	}
	var q *chatpb.QueueRef
	if wait {
		q = r.awaitQueue(mailbox.RoleSpace, slot, list)
	} else {
		q = r.queueRef(mailbox.RoleSpace, slot, list)
	}
	if q == nil {
		return nil, 0, ErrNoCard
	}
	q.Role = chatpb.QueueRole_QUEUE_ROLE_LINK // what a link intro names
	h := sha256.New()
	for _, p := range [][]byte{prekeys, anchors, q.GetQueue()} {
		_ = binary.Write(h, binary.BigEndian, uint32(len(p)))
		h.Write(p)
	}
	mark := h.Sum(nil)

	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	var kept myOwnCard
	now := r.clock.Now()
	if raw, err := kv.Get([]byte("mine")); err == nil && json.Unmarshal(raw, &kept) == nil && slices.Equal(kept.Mark, mark) &&
		now.Sub(time.Unix(kept.At, 0)) < ownCardRenew {
		return kept.Card, kept.Seq, nil
	}
	intro, err := proto.Marshal(&chatpb.LinkIntro{Prekeys: prekeys, Anchors: anchors, Queue: q}) // no device list: card.go
	if err != nil {
		return nil, 0, err
	}
	seq := max(uint64(now.Unix()), kept.Seq+1)
	card, err := devlink.SealDeviceCard(r.cfg.Device.Sign, r.cfg.Device.Public(), seq, intro)
	if err != nil {
		return nil, 0, err
	}
	raw, err := json.Marshal(myOwnCard{Mark: mark, Seq: seq, Card: card, At: now.Unix()})
	if err != nil {
		return nil, 0, err
	}
	return card, seq, kv.Put([]byte("mine"), raw)
}

// OwnCardFor is the card of this device to hand to the device key (the package of a link): it counts as given.
func (r *Runtime) OwnCardFor(key []byte) ([]byte, error) {
	k, err := keys.Parse(key)
	if err != nil {
		return nil, err
	}
	card, seq, err := r.ownCard(true)
	if err != nil {
		return nil, err
	}
	return card, r.ownKV().Put(sentKey(k.ID()), binary.BigEndian.AppendUint64(nil, seq))
}

// TakeOwnCard keeps the card of another device of the account; what waits for it goes then.
func (r *Runtime) TakeOwnCard(raw []byte) error {
	c, err := devlink.OpenDeviceCard(raw)
	if err != nil {
		return err
	}
	return r.takeOwnCard(c, raw)
}

func (r *Runtime) takeOwnCard(c *devlink.DeviceCard, raw []byte) error {
	kv := r.ownKV()
	if kv == nil {
		return ErrNoCard
	}
	dl, err := r.ownDeviceList()
	if err != nil {
		return err
	}
	if r.Revoked() || !dl.Contains(c.Device) || c.Device.Equal(r.cfg.Device.Public()) {
		return ErrStrangeCard
	}
	if _, _, _, err := r.readCard(c, dl); err != nil {
		return err
	}
	dev := c.Device.ID()
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	if _, old, ok := r.keptCardOf(dev); ok && c.Seq <= old.Seq {
		return ErrOldCard
	}
	moved := true
	if _, old, ok := r.keptCardOf(dev); ok {
		moved = queueOf(old) != queueOf(c)
	}
	rec, err := json.Marshal(keptCard{Card: raw, List: dl.Env.Raw})
	if err != nil {
		return err
	}
	if err := kv.Put(cardKey(dev), rec); err != nil {
		return err
	}
	self := r.identity.NodeID
	r.RetryChat(&self)
	if moved { // it may have missed the list sent to the queue it left
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			if r.DeviceRole().Primary {
				r.sendDeviceList(c.Device)
			}
		}()
	}
	return nil
}

func queueOf(c *devlink.DeviceCard) string {
	li := &chatpb.LinkIntro{}
	_ = proto.Unmarshal(c.Intro, li)
	return string(li.GetQueue().GetQueue())
}

// readCard checks what a card says against the account: its anchors are signed by the account and its prekeys are of
// the device that signed the card.
func (r *Runtime) readCard(c *devlink.DeviceCard, dl *objects.DeviceList) (*chatpb.LinkIntro, *objects.Anchors, *objects.Prekeys, error) {
	// not chatpb.ParseLinkIntro: the intro of a card has no device list, the receiver checks against its own
	li := &chatpb.LinkIntro{}
	if proto.Unmarshal(c.Intro, li) != nil {
		return nil, nil, nil, devlink.ErrCard
	}
	if q := li.GetQueue(); len(q.GetAnchor()) != 32 || len(q.GetQueue()) != 16 || q.GetRole() != chatpb.QueueRole_QUEUE_ROLE_LINK {
		return nil, nil, nil, devlink.ErrCard
	}
	now := r.clock.Now()
	an, err := objects.VerifyAnchors(li.GetAnchors(), now, 0)
	if err != nil || an.NodeID != [32]byte(r.identity.NodeID) {
		return nil, nil, nil, devlink.ErrCard
	}
	pk, err := objects.VerifyPrekeys(li.GetPrekeys(), now)
	if err != nil || pk.DeviceID != c.Device.ID() || !pk.VouchedBy(dl) {
		return nil, nil, nil, devlink.ErrCard
	}
	return li, an, pk, nil
}

func (r *Runtime) keptCardOf(dev [32]byte) (keptCard, *devlink.DeviceCard, bool) {
	var rec keptCard
	kv := r.ownKV()
	if kv == nil {
		return rec, nil, false
	}
	raw, err := kv.Get(cardKey(dev))
	if err != nil || json.Unmarshal(raw, &rec) != nil {
		return rec, nil, false
	}
	c, err := devlink.OpenDeviceCard(rec.Card)
	return rec, c, err == nil
}

// HasOwnCard says whether the card of the device key is kept.
func (r *Runtime) HasOwnCard(key []byte) bool {
	k, err := keys.Parse(key)
	if err != nil {
		return false
	}
	_, _, ok := r.keptCardOf(k.ID())
	return ok
}

// ownPeers is chat.OwnPeers over the kept cards.
type ownPeers struct{ r *Runtime }

// Peer implements chat.OwnPeers.
func (o ownPeers) Peer(device [32]byte) (*dht.Resolved, []chat.MailTarget, bool) {
	rec, c, ok := o.r.keptCardOf(device)
	if !ok {
		return nil, nil, false
	}
	dl, err := o.r.ownDeviceList()
	if err != nil || !dl.Contains(c.Device) { // removed: it is told so under the list it knows
		if dl, err = objects.VerifyKeptDeviceList(rec.List); err != nil {
			return nil, nil, false
		}
	}
	li, an, pk, err := o.r.readCard(c, dl)
	if err != nil {
		return nil, nil, false
	}
	return &dht.Resolved{Devices: dl, Prekeys: []*objects.Prekeys{pk}}, o.r.targets(li.GetQueue(), an.List), true
}

// Writer implements chat.OwnPeers: only a device of the present list is read. A removed one is written to, not heard.
func (o ownPeers) Writer(device [32]byte, prekeys []byte) (*dht.Resolved, bool) {
	dl, err := o.r.ownDeviceList()
	if err != nil {
		return nil, false
	}
	pk, err := objects.VerifyPrekeys(prekeys, o.r.clock.Now())
	if err != nil || pk.DeviceID != device || !pk.VouchedBy(dl) {
		return nil, false
	}
	return &dht.Resolved{Devices: dl, Prekeys: []*objects.Prekeys{pk}}, true
}

// Lost implements chat.OwnPeers.
func (o ownPeers) Lost(device [32]byte) {
	o.r.own.mu.Lock()
	defer o.r.own.mu.Unlock()
	if o.r.own.lost == nil {
		o.r.own.lost = map[[32]byte]bool{}
	}
	o.r.own.lost[device] = true
}

// takeCardSeed takes in the card the host left (OwnCardSeedKey), once.
func (r *Runtime) takeCardSeed(kv KV) {
	raw, err := kv.Get([]byte(OwnCardSeedKey))
	if err != nil || len(raw) == 0 {
		return
	}
	err = r.TakeOwnCard(raw)
	if err == nil || errors.Is(err, devlink.ErrCard) || errors.Is(err, ErrOldCard) || errors.Is(err, ErrStrangeCard) {
		_ = kv.Delete([]byte(OwnCardSeedKey))
	}
	if err != nil {
		r.log.Debug("node: the card of the link", "err", err)
	}
}

// OwnDevicesTick gives each other device with a card the card of this one, if it has not seen the present one, leaves
// that card in the directory and looks there for the cards no queue leads to any more.
func (r *Runtime) OwnDevicesTick() {
	svc, kv := r.Chat(), r.ownKV()
	if svc == nil || kv == nil || r.Revoked() {
		return
	}
	r.takeCardSeed(kv)
	var others []keys.AKey
	for _, d := range r.AccountDevices() {
		if k, err := keys.Parse(d.Key); err == nil && !d.This {
			others = append(others, k)
		}
	}
	if len(others) == 0 {
		return // nobody to give it to: no queue is made for a single device
	}
	dir := r.ownDir()
	if dir != nil {
		r.findOwnCards(dir, others)
	}
	card, seq, err := r.ownCard(false)
	if err != nil {
		return
	}
	if dir != nil {
		r.leaveOwnRecords(dir, kv, others, seq)
	}
	r.sendOwnCard(svc, kv, others, card, seq)
	if r.DeviceRole().Primary {
		r.passCardsOn(svc, kv, others)
	}
	r.shareContacts(svc, kv, others)
}

// sendOwnCard gives the card of this device to each device it has a card of and that has not seen this one.
func (r *Runtime) sendOwnCard(svc *chat.Service, kv KV, others []keys.AKey, card []byte, seq uint64) {
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	for _, k := range others {
		dev := k.ID()
		if _, _, ok := r.keptCardOf(dev); !ok {
			continue
		}
		if v, err := kv.Get(sentKey(dev)); err == nil && len(v) == 8 && binary.BigEndian.Uint64(v) >= seq {
			continue
		}
		m := &chatpb.PersonalMessageProto{Metadata: devlink.CardPrefix + base64.StdEncoding.EncodeToString(card)}
		if err := svc.SendOwnWire(dev, m, ownWireLife); err != nil {
			r.log.Debug("node: card for an own device", "err", err)
			continue
		}
		_ = kv.Put(sentKey(dev), binary.BigEndian.AppendUint64(nil, seq))
	}
}

// passCardsOn is the main device giving every device the cards of the others: two linked devices have no other way to
// each other. A card goes again when it is new, when the card of the receiver is (it may have moved), and once a week.
func (r *Runtime) passCardsOn(svc *chat.Service, kv KV, others []keys.AKey) {
	dl, err := r.ownDeviceList()
	if err != nil {
		return
	}
	now := r.clock.Now()
	for _, to := range others {
		target := to.ID()
		_, theirs, ok := r.keptCardOf(target)
		if !ok {
			continue
		}
		listSent := false
		for _, of := range others {
			dev := of.ID()
			rec, c, ok := r.keptCardOf(dev)
			if !ok || dev == target {
				continue
			}
			if _, _, _, err := r.readCard(c, dl); err != nil {
				continue
			}
			mark := binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint64(nil, c.Seq), theirs.Seq)
			was, err := kv.Get(passedKey(target, dev))
			if err == nil && len(was) == 24 && bytes.Equal(was[:16], mark) &&
				now.Sub(time.Unix(int64(binary.BigEndian.Uint64(was[16:])), 0)) < ownCardRenew {
				continue
			}
			if err != nil && !listSent { // a receiver that does not know the device yet would drop its card
				r.sendDeviceList(to)
				listSent = true
			}
			m := &chatpb.PersonalMessageProto{Metadata: devlink.CardPrefix + base64.StdEncoding.EncodeToString(rec.Card)}
			if err := svc.SendOwnWire(target, m, ownWireLife); err != nil {
				r.log.Debug("node: card passed on to an own device", "err", err)
				continue
			}
			_ = kv.Put(passedKey(target, dev), binary.BigEndian.AppendUint64(mark, uint64(now.Unix())))
		}
	}
}

// isPrimaryDevice reports that the device is the main one of the present list.
func (r *Runtime) isPrimaryDevice(device [32]byte) bool {
	dl, err := r.ownDeviceList()
	if err != nil {
		return false
	}
	k, err := keys.Parse(dl.Primary())
	return err == nil && k.ID() == device
}

// leaveOwnRecords puts the card of this device into the directory, once for each of the other devices. A node that is
// not listed (no listener: a phone, a client) stores nothing there (dht.md §7).
func (r *Runtime) leaveOwnRecords(dir ownDirectory, kv KV, others []keys.AKey, seq uint64) {
	listed := r.listed()
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	if !listed && !r.own.asListed {
		r.own.published = nil // what was registered is withdrawn: left anew when the node is listed again
		return
	}
	var mine myOwnCard
	if raw, err := kv.Get([]byte("mine")); err != nil || json.Unmarshal(raw, &mine) != nil || mine.Seq != seq {
		return
	}
	now := r.clock.Now()
	for _, k := range others {
		to := string(binary.BigEndian.AppendUint64(nil, seq)) + string(k)
		if r.own.published[to] {
			continue
		}
		name := hex.EncodeToString(k)
		record := mine.Records[name]
		if record == nil {
			var err error
			record, err = r.cfg.Device.SealOwnRecord([32]byte(r.identity.NodeID), k, mine.Card, seq, uint64(now.Add(ownRecordLife).Unix()))
			if err != nil {
				r.log.Debug("node: record of this device", "err", err)
				continue
			}
			if mine.Records == nil {
				mine.Records = map[string][]byte{}
			}
			mine.Records[name] = record
			raw, err := json.Marshal(mine)
			if err != nil || kv.Put([]byte("mine"), raw) != nil {
				continue
			}
		}
		if err := dir.Publish(record); err != nil {
			r.log.Debug("node: record of this device", "err", err)
			continue
		}
		if r.own.published == nil {
			r.own.published = map[string]bool{}
		}
		r.own.published[to] = true
	}
}

func (r *Runtime) ownDir() ownDirectory {
	r.own.mu.Lock()
	dir := r.own.dir
	r.own.mu.Unlock()
	if dir != nil {
		return dir
	}
	if cl := r.DHT(); cl != nil {
		return cl
	}
	return nil
}

// findOwnCards looks in the directory for the cards of the devices that have none that works: none, one that cannot be
// read, one that should have been replaced, or one whose queues took nothing.
func (r *Runtime) findOwnCards(dir ownDirectory, others []keys.AKey) {
	dl, err := r.ownDeviceList()
	if err != nil {
		return
	}
	now := r.clock.Now()
	for _, k := range others {
		dev := k.ID()
		_, c, ok := r.keptCardOf(dev)
		if ok {
			_, _, _, err = r.readCard(c, dl)
		}
		r.own.mu.Lock()
		need := !ok || err != nil || now.Sub(time.Unix(int64(c.Seq), 0)) > ownCardStale || r.own.lost[dev]
		if at, was := r.own.asked[dev]; !need || was && now.Sub(at) < ownLookupPause {
			r.own.mu.Unlock()
			continue
		}
		if r.own.asked == nil {
			r.own.asked = map[[32]byte]time.Time{}
		}
		r.own.asked[dev] = now
		r.own.mu.Unlock()
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			if err := r.findOwnCard(dir, k); err != nil && !errors.Is(err, ErrOldCard) {
				r.log.Debug("node: the card of an own device in the directory", "err", err)
			}
		}()
	}
}

func (r *Runtime) findOwnCard(dir ownDirectory, k keys.AKey) error {
	account := [32]byte(r.identity.NodeID)
	id, err := r.cfg.Device.OwnRecordID(account, k)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.ctx, ownAskDirectory)
	defer cancel()
	env, err := dir.Get(ctx, objects.LabelOwnDevices, id)
	if err != nil {
		return err
	}
	raw, err := r.cfg.Device.OpenOwnRecord(account, k, env)
	if err != nil {
		return err
	}
	c, err := devlink.OpenDeviceCard(raw)
	if err != nil {
		return err
	}
	if !c.Device.Equal(k) {
		return ErrStrangeCard
	}
	if err := r.takeOwnCard(c, raw); err != nil {
		return err
	}
	dev := k.ID()
	r.own.mu.Lock()
	defer r.own.mu.Unlock()
	delete(r.own.lost, dev)
	return r.ownKV().Delete(sentKey(dev)) // it may not know where this one is now either
}

// tellDeviceList puts the present list of the account into the queue of every other device, and of removed (the one
// taken off it).
func (r *Runtime) tellDeviceList(removed ...keys.AKey) {
	svc := r.Chat()
	if svc == nil {
		return
	}
	svc.ForgetOwnDevices()
	var to []keys.AKey
	for _, k := range removed {
		if r.HasOwnCard(k) { // one that gave no card has no queue to be told in, now or later
			to = append(to, k)
		}
	}
	for _, d := range r.AccountDevices() {
		if !d.This {
			to = append(to, d.Key)
		}
	}
	r.sendDeviceList(to...)
}

func (r *Runtime) sendDeviceList(to ...keys.AKey) {
	svc := r.Chat()
	if svc == nil {
		return
	}
	dl, err := r.ownDeviceList()
	if err != nil {
		return
	}
	m := &chatpb.PersonalMessageProto{Metadata: devlink.ListPrefix + base64.StdEncoding.EncodeToString(dl.Env.Raw)}
	for _, key := range to {
		k, err := keys.Parse(key)
		if err != nil {
			continue
		}
		if err := svc.SendOwnWire(k.ID(), m, ownWireLife); err != nil {
			r.log.Debug("node: device list for an own device", "err", err)
		}
	}
}

// takeDeviceList takes a list the device from of the account sent. Which list is taken is the rule of every list
// (objects.md §6); the list of a takeover is taken here only from the device that took over.
func (r *Runtime) takeDeviceList(from [32]byte, raw []byte) error {
	now := r.clock.Now()
	dl, err := objects.VerifyCarriedDeviceList(raw, now)
	if err != nil || dl.NodeID != [32]byte(r.identity.NodeID) || r.cardBook == nil {
		return errors.New("node: not a list of this account")
	}
	cur, err := r.ownDeviceList()
	if err != nil {
		return err
	}
	if by := dl.By(); dl.ResetSeq() > cur.ResetSeq() && (by == nil || by.ID() != from) {
		return errors.New("node: a takeover passed on by another device")
	}
	r.sawList(dl.Env.Seq)
	if err := r.cardBook.AddDeviceList(dl); err != nil && !errors.Is(err, objects.ErrEquivocation) {
		return err
	}
	got, err := r.accountList()
	if err != nil {
		return err
	}
	if svc := r.Chat(); svc != nil {
		svc.ForgetOwnDevices()
	}
	if got != nil && got.Newer(dl) { // this device signed again what it was handed (it is primary now)
		r.tellDeviceList()
	}
	return nil
}

// copyPrefix starts the wire of a copy of a direct chat (sync.md); the node ID of the contact follows, and after "|"
// the contact's signed device list: a linked device may have no other way to the contact's key.
const copyPrefix = "fogself1:"

func (r *Runtime) carryContactList(m *chatpb.PersonalMessageProto) *chatpb.PersonalMessageProto {
	id, ok := strings.CutPrefix(m.GetMetadata(), copyPrefix)
	b, err := hex.DecodeString(id)
	if !ok || err != nil || len(b) != 32 || r.cardBook == nil {
		return m
	}
	dl := r.cardBook.DeviceList([32]byte(b))
	if dl == nil {
		return m
	}
	out := proto.Clone(m).(*chatpb.PersonalMessageProto)
	out.Metadata += "|" + base64.StdEncoding.EncodeToString(dl.Env.Raw)
	return out
}

// takeContactList keeps the list a copy brought and takes it off the wire.
func (r *Runtime) takeContactList(m *chatpb.PersonalMessageProto) *chatpb.PersonalMessageProto {
	meta, list, found := strings.Cut(m.GetMetadata(), "|")
	if !found || !strings.HasPrefix(meta, copyPrefix) {
		return m
	}
	out := proto.Clone(m).(*chatpb.PersonalMessageProto)
	out.Metadata = meta
	raw, err := decodeWire(list, objects.MaxDevicesEnvelope)
	if err != nil || r.cardBook == nil {
		return out
	}
	dl, err := objects.VerifyCarriedDeviceList(raw, r.clock.Now())
	if err == nil && meta == copyPrefix+hex.EncodeToString(dl.NodeID[:]) && dl.NodeID != [32]byte(r.identity.NodeID) {
		_ = r.cardBook.AddDeviceList(dl) // an older or a conflicting list: the kept one decides
	}
	return out
}

func (r *Runtime) ownMember(device [32]byte) bool {
	return slices.ContainsFunc(r.AccountDevices(), func(d DeviceInfo) bool {
		k, err := keys.Parse(d.Key)
		return err == nil && k.ID() == device
	})
}

// decodeWire reads the base64 of a wire that carries at most limit bytes; a longer one is not decoded.
func decodeWire(s string, limit int) ([]byte, error) {
	if len(s) > base64.StdEncoding.EncodedLen(limit) {
		return nil, errLongWire
	}
	return base64.StdEncoding.DecodeString(s)
}

var errLongWire = errors.New("node: a wire longer than what it carries")

// ownWires takes the cards and lists of the other devices out of what chat/2 delivers; the rest goes to next.
func (r *Runtime) ownWires(next func(chat.Incoming) error) func(chat.Incoming) error {
	return func(in chat.Incoming) error {
		meta := in.Message.GetMetadata()
		own := in.From == [32]byte(r.identity.NodeID)
		if own {
			if !r.ownMember(in.Device) { // removed, or never listed: it holds the account key and still is not one of us
				r.log.Debug("node: wire of a device that is not of the account")
				return nil
			}
			in.Message = r.takeContactList(in.Message)
		}
		if !own || !strings.HasPrefix(meta, "fogd1") {
			if next == nil {
				return nil
			}
			return next(in)
		}
		var err error
		if b, ok := strings.CutPrefix(meta, devlink.CardPrefix); ok {
			var raw []byte
			var c *devlink.DeviceCard
			if raw, err = decodeWire(b, devlink.MaxDeviceCard); err == nil {
				c, err = devlink.OpenDeviceCard(raw)
			}
			if err == nil && c.Device.ID() != in.Device && !r.isPrimaryDevice(in.Device) {
				err = ErrStrangeCard // a card comes from its device or from the main one
			}
			if err == nil {
				err = r.takeOwnCard(c, raw)
			}
		} else if b, ok := strings.CutPrefix(meta, chat.ContactWirePrefix); ok {
			if err = errContactRecord; len(b) <= maxContactRecord {
				err = r.takeContact([]byte(b))
			}
		} else if b, ok := strings.CutPrefix(meta, devlink.ListPrefix); ok {
			var raw []byte
			if r.fromEarlierQueue(in.Envelope) {
				err = errors.New("node: a device list in a queue left behind")
			} else if raw, err = decodeWire(b, objects.MaxDevicesEnvelope); err == nil {
				err = r.takeDeviceList(in.Device, raw)
			}
		}
		if err != nil && !errors.Is(err, ErrOldCard) {
			r.log.Debug("node: wire of an own device", "err", err)
		}
		return nil
	}
}
