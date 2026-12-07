package node

// What a device knows of a contact goes to the other devices of its account: the introduction (keys, mail anchors and
// queues, meeting secret), the device list, the cards and the passes of the contact (sync.md, "contacts"). A hidden
// contact is in no directory, so a linked device has no other way to it. A pass is a bearer secret: it travels in the
// channel of the own devices only and is never logged.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"google.golang.org/protobuf/proto"
)

const (
	// maxContactRecord bounds the record of one contact: it goes in one letter, beside an introduction.
	maxContactRecord = 28 << 10
	contactMark      = "contact:"
)

var errContactRecord = errors.New("node: a contact record that does not hold")

type contactRecord struct {
	Account []byte        `json:"a"`
	List    []byte        `json:"l,omitempty"`
	Intro   []byte        `json:"i,omitempty"`
	Cards   [][]byte      `json:"c,omitempty"`
	Passes  []contactPass `json:"p,omitempty"`
}

type contactPass struct {
	Device []byte `json:"d"`
	Secret []byte `json:"s"`
	Until  int64  `json:"t"`
	Shared bool   `json:"h,omitempty"`
}

// wire is the record as it goes: the list is left out when it does not fit (the introduction carries one), then cards.
func (c *contactRecord) wire() (string, bool) {
	w := *c
	for {
		raw, err := json.Marshal(&w)
		switch {
		case err != nil:
			return "", false
		case len(raw) <= maxContactRecord:
			return devlink.ContactPrefix + string(raw), true
		case len(w.List) > 0 && len(w.Intro) > 0:
			w.List = nil
		case len(w.Cards) > 0:
			w.Cards = w.Cards[:len(w.Cards)-1]
		default:
			return "", false
		}
	}
}

func (c *contactRecord) empty() bool {
	return len(c.Intro) == 0 && len(c.Cards) == 0 && len(c.Passes) == 0
}

// mark names what a record says. The term of a pass moves with every session, so it counts by the day.
func (c *contactRecord) mark() []byte {
	h := sha256.New()
	put := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	put(c.List)
	put(c.Intro)
	for _, card := range c.Cards {
		put(card)
	}
	for _, p := range c.Passes {
		put(p.Device)
		put(p.Secret)
		put(binary.BigEndian.AppendUint64(nil, uint64(p.Until/86400)))
		put([]byte{map[bool]byte{true: 1}[p.Shared]})
	}
	return h.Sum(nil)
}

// passesByAccount are the live passes this device holds, by the account that gave them.
func (r *Runtime) passesByAccount() map[[32]byte][]contactPass {
	out := map[[32]byte][]contactPass{}
	if r.reach.store == nil {
		return out
	}
	now := r.clock.Now()
	if err := r.reach.store.each(func(_ []byte, e reachEntry) {
		if now.Before(e.notAfter) {
			device := e.device
			out[e.node] = append(out[e.node], contactPass{Device: device[:], Secret: e.secret, Until: e.notAfter.Unix(), Shared: e.shared})
		}
	}); err != nil {
		r.log.Debug("node: passes of contacts", "err", err)
	}
	return out
}

func (r *Runtime) contactRecordOf(account [32]byte, passes []contactPass) *contactRecord {
	c := &contactRecord{Account: bytes.Clone(account[:]), Passes: slices.Clone(passes)}
	slices.SortFunc(c.Passes, func(a, b contactPass) int { return bytes.Compare(a.Device, b.Device) })
	if kd := r.knownUp.Load(); kd != nil {
		c.Intro = kd.IntroductionBytes(account)
	}
	dl := r.cardBook.DeviceList(account)
	if dl == nil {
		return c
	}
	c.List = dl.Env.Raw
	var ids [][32]byte
	for _, d := range dl.Devices() {
		if k, err := keys.Parse(d.GetKey()); err == nil {
			ids = append(ids, k.ID())
		}
	}
	slices.SortFunc(ids, func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })
	for _, id := range ids[:min(len(ids), chat.MaxKnownDevices)] {
		if card := r.cardBook.Latest(id); card != nil && card.NodeID == account {
			c.Cards = append(c.Cards, card.Env.Raw)
		}
	}
	return c
}

func contactMarkKey(device, account [32]byte) []byte {
	return slices.Concat([]byte(contactMark), device[:], account[:])
}

// shareContacts sends each own device what it has not been told of the contacts: everything to a new one, then what
// changed.
func (r *Runtime) shareContacts(svc *chat.Service, kv KV, others []keys.AKey) {
	var to [][32]byte
	for _, k := range others {
		if _, _, ok := r.keptCardOf(k.ID()); ok {
			to = append(to, k.ID())
		}
	}
	if len(to) == 0 {
		return
	}
	r.own.contacts.Lock()
	defer r.own.contacts.Unlock()
	passes := r.passesByAccount()
	accounts := map[[32]byte]bool{}
	for a := range passes {
		accounts[a] = true
	}
	if kd := r.knownUp.Load(); kd != nil {
		for _, a := range kd.IntroducedAccounts() {
			accounts[a] = true
		}
	}
	for account := range accounts {
		if account == [32]byte(r.identity.NodeID) || !r.contactAccepted(account) || r.barred(account) {
			continue
		}
		c := r.contactRecordOf(account, passes[account])
		if c.empty() {
			continue
		}
		mark := c.mark()
		var wire string
		for _, device := range to {
			if v, err := kv.Get(contactMarkKey(device, account)); err == nil && bytes.Equal(v, mark) {
				continue
			}
			if wire == "" {
				var ok bool
				if wire, ok = c.wire(); !ok {
					r.log.Debug("node: the record of a contact is too large to share")
					break
				}
			}
			if err := svc.SendOwnWire(device, &chatpb.PersonalMessageProto{Metadata: wire}, ownWireLife); err != nil {
				r.log.Debug("node: a contact for an own device", "err", err)
				continue
			}
			r.own.contactWires.Add(1)
			_ = kv.Put(contactMarkKey(device, account), mark)
		}
	}
}

// takeContact keeps what another device of the account knows of a contact, as if this device had been told. The
// caller has checked that the wire came from a device of the account.
func (r *Runtime) takeContact(raw []byte) error {
	var c contactRecord
	if len(raw) > maxContactRecord || json.Unmarshal(raw, &c) != nil || len(c.Account) != 32 ||
		len(c.Cards) > chat.MaxKnownDevices || len(c.Passes) > chat.MaxKnownDevices {
		return errContactRecord
	}
	account := [32]byte(c.Account)
	kv := r.ownKV()
	if account == [32]byte(r.identity.NodeID) || r.barred(account) || kv == nil {
		return nil
	}
	r.own.contacts.Lock()
	defer r.own.contacts.Unlock()
	before := r.contactRecordOf(account, r.passesByAccount()[account])
	r.keepContact(account, &c)
	after := r.contactRecordOf(account, r.passesByAccount()[account])
	// what came from an own device is not sent round again; what this device had not told yet still goes
	for _, d := range r.AccountDevices() {
		k, err := keys.Parse(d.Key)
		if err != nil || d.This {
			continue
		}
		key := contactMarkKey(k.ID(), account)
		if v, err := kv.Get(key); before.empty() || err == nil && bytes.Equal(v, before.mark()) {
			_ = kv.Put(key, after.mark())
		}
	}
	r.RetryChat((*NodeID)(&account))
	return nil
}

func (r *Runtime) keepContact(account [32]byte, c *contactRecord) {
	now := r.carrierClock.Now()
	if len(c.List) > 0 {
		if dl, err := objects.VerifyCarriedDeviceList(c.List, now); err == nil && dl.NodeID == account {
			_ = r.cardBook.AddDeviceList(dl) // an older one: the kept list decides
		}
	}
	for _, b := range c.Cards {
		if card, err := objects.VerifyCard(b, now); err == nil && card.NodeID == account {
			_, _ = r.cardBook.Add(card)
		}
	}
	if kd := r.knownUp.Load(); kd != nil && len(c.Intro) > 0 {
		in := &chatpb.Intro{}
		err := proto.Unmarshal(c.Intro, in)
		if err == nil {
			err = kd.Offer(account, in)
		}
		if err != nil {
			r.log.Debug("node: the introduction of a contact from an own device", "err", err)
		}
	}
	r.reach.grants.Lock()
	defer r.reach.grants.Unlock()
	if r.reach.store == nil {
		return
	}
	clock := r.clock.Now()
	for _, p := range c.Passes {
		until := time.Unix(p.Until, 0)
		if len(p.Device) != 32 || len(p.Secret) != frame.PassGrantSecretLen || !clock.Before(until) || until.After(clock.Add(maxGrantTerm)) {
			continue
		}
		device := [32]byte(p.Device)
		if old, ok := r.reach.store.get(device, clock); ok && (old.node != account || !until.After(old.notAfter) && !(old.shared && !p.Shared)) {
			continue
		}
		if err := r.reach.store.put(reachEntry{secret: p.Secret, notAfter: until, node: account, device: device, shared: p.Shared}); err != nil {
			r.log.Warn("node: the pass of a contact was not kept", "err", err)
		}
	}
}
