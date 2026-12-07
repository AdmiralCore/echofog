package convlog

import (
	"bytes"
	"crypto/ed25519"
	"errors"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// Every device of an account signs with the account key, so an account on several devices has each event signed by
// the writing device too (Event.device_sig), and its primary device records in a group which devices there are
// (KindDevices: the device list and the heads of the account's chains). Once a record removes a device, an event of
// the account counts only if a device that is not removed signed it, or the records had seen it (services.md §10.6,
// with the threat model: a client that forges lists with the account key is not stopped).

// KindDevices is a record of the devices of its author, written by the primary one.
const KindDevices uint32 = 21

// TakeoverMetadata marks the system message a copy shows for a takeover of a member's account.
const TakeoverMetadata = `{"system":"devices_takeover"}`

const takeoverText = "Устройства участника сменились (захват аккаунта)"

// maxDeviceRecords bounds the records one author may have in one conversation.
const maxDeviceRecords = 32

// maxTakeoverNotices bounds the takeovers of one author a conversation names: the author chooses reset_seq.
const maxTakeoverNotices = 3

// deviceMark is what an event says of the device that wrote it.
type deviceMark struct {
	lane     uint32
	sig, msg []byte // msg is what the device signed
}

func deviceBytes(e *Event) []byte { return append([]byte("echofog-ev-dev-v1"), unsignedByDevice(e)...) }

func markOf(e *Event) deviceMark {
	if len(e.DeviceSig) == 0 || len(e.Lane) == 0 {
		return deviceMark{}
	}
	return deviceMark{lane: uint32(e.Lane[0]), sig: e.DeviceSig, msg: deviceBytes(e)}
}

func (d deviceMark) by(key []byte) bool {
	k, err := keys.Parse(key)
	return err == nil && d.sig != nil && keys.Verify(k, d.msg, d.sig) == nil
}

// deviceRecord is one record, verified.
type deviceRecord struct {
	at      pos
	author  types.PeerID
	list    []byte
	reset   uint64
	removed []string
	listed  map[uint32]string // lane -> device key
	seen    []chainHash
	past    chainSet // the causal past of seen; computed when first asked
}

// readRecord checks a record: a device list of the author, and the signature of the primary device it names.
func readRecord(e *Event) (*deviceRecord, error) {
	var b DevicesBody
	if proto.Unmarshal(e.Body, &b) != nil || len(b.Seen) > maxSeen {
		return nil, ErrBadBody
	}
	dl, err := objects.VerifyKeptDeviceList(b.List)
	if err != nil || !bytes.Equal(dl.Account.Key(), e.Author) {
		return nil, ErrBadBody
	}
	r := &deviceRecord{at: pos{e.Lamport, idOf(e).String()}, author: AuthorID(e), list: b.List, reset: dl.ResetSeq(),
		listed: map[uint32]string{}}
	mark := markOf(e)
	signed := false
	for _, d := range dl.Devices() {
		if d.GetLane() == 0 {
			continue
		}
		r.listed[d.GetLane()] = string(d.GetKey())
		if d.GetFlags()&objects.DevicePrimary != 0 && d.GetLane() == mark.lane && mark.by(d.GetKey()) {
			signed = true
		}
	}
	if !signed {
		return nil, ErrBadBody
	}
	for _, k := range dl.Revoked() {
		r.removed = append(r.removed, string(k))
	}
	for _, h := range b.Seen {
		if len(h) != hashLen {
			return nil, ErrBadBody
		}
		r.seen = append(r.seen, chainHash(h))
	}
	return r, nil
}

func (m *members) addRecord(r *deviceRecord) {
	for _, x := range m.records {
		if x.at == r.at {
			return
		}
	}
	m.records = append(m.records, r)
	m.invalidate()
}

func (m *members) pastOfRecord(r *deviceRecord) chainSet {
	if r.past == nil {
		r.past = m.pastOf(newChains(), r.author, r.seen)
	}
	return r.past
}

// deviceCut reports whether the records of author take away the event with full hash h that says d of its device.
// Without the signature of a device that stays, an event counts only for what the records had seen: every record
// that removes its signer, or every record at all when no signature verifies. More records only take more away.
func (m *members) deviceCut(author types.PeerID, h chainHash, d deviceMark) bool {
	removed := map[string]bool{}
	recorded := false
	for _, r := range m.records {
		if r.author == author {
			recorded = true
			for _, k := range r.removed {
				removed[k] = true
			}
		}
	}
	if !recorded {
		return false
	}
	signer := ""
	for _, r := range m.records {
		if k := r.listed[d.lane]; r.author == author && k != "" && signer != k && d.by([]byte(k)) {
			signer = k
			break
		}
	}
	if signer != "" && !removed[signer] {
		return false
	}
	for _, r := range m.records {
		if r.author != author {
			continue
		}
		applies := signer == ""
		for _, k := range r.removed {
			applies = applies || k == signer
		}
		if applies && !m.pastOfRecord(r).has(h) {
			return true
		}
	}
	return false
}

// SetDeviceSigner sets the key of this device: it signs the events written in a lane.
func (l *Log) SetDeviceSigner(sign func([]byte) ([]byte, error)) { l.deviceSign.Store(&sign) }

func (l *Log) signByDevice(e *Event) error {
	f := l.deviceSign.Load()
	if f == nil || len(e.Lane) == 0 {
		return nil
	}
	sig, err := (*f)(deviceBytes(e))
	if err != nil {
		return err
	}
	if len(sig) != ed25519.SignatureSize {
		return errors.New("device signature has the wrong size")
	}
	e.DeviceSig = sig
	return nil
}

// NoteDevices records the account's device list in the group c, when there is something to say there: the list
// removes a device or took the account over, or the group has a record of ours that holds another list. raw is nil
// when nothing was written. Only the primary device's record counts.
func (l *Log) NoteDevices(c Conv, list []byte) (raw []byte, id EventID, err error) {
	if c.Kind != KindGroup {
		return nil, EventID{}, nil
	}
	dl, err := objects.VerifyKeptDeviceList(list)
	if err != nil {
		return nil, EventID{}, err
	}
	l.mu.Lock()
	var last *deviceRecord
	for _, r := range l.membersOf(l.bc(c.ID)).records {
		if r.author == l.self && (last == nil || last.at.less(r.at)) {
			last = r
		}
	}
	l.mu.Unlock()
	if last == nil && len(dl.Revoked()) == 0 && dl.ResetSeq() == 0 || last != nil && bytes.Equal(last.list, list) {
		return nil, EventID{}, nil
	}
	return l.Append(c, Draft{Kind: KindDevices, Body: encodeBody(&DevicesBody{List: list})})
}

// withHeads fills in what a record of ours has seen of our chains. Call with l.mu held.
func (l *Log) withHeads(c Conv, bc string, body []byte) ([]byte, error) {
	var b DevicesBody
	if err := proto.Unmarshal(body, &b); err != nil {
		return nil, ErrBadBody
	}
	if len(b.Seen) == 0 {
		heads, err := l.heads(c, bc, l.self)
		if err != nil {
			return nil, err
		}
		b.Seen = heads
	}
	return encodeBody(&b), nil
}

// applyDevices takes a record. It may take away, or give back, what is applied already: the conversation is
// weighed again.
func (l *Log) applyDevices(t *txn, e *Event, idHex string, raw []byte, mode applyMode) error {
	if t.c.Kind != KindGroup {
		return ErrForbidden
	}
	r, err := readRecord(e)
	if err != nil {
		return err
	}
	if !l.known(t.c, t.bc, e) {
		return ErrNotParticipant
	}
	m := l.membersOf(t.bc)
	named, count := false, 0
	for _, x := range m.records {
		if x.author == r.author {
			count++
			named = named || x.reset == r.reset && x.at.less(r.at)
		}
	}
	if mode == modeNew {
		if count >= maxDeviceRecords {
			return ErrQuota
		}
		t.put(deviceKey(t.bc, idHex), raw)
		m.addRecord(r)
		if t.meta.maxOf(r.author) > 0 {
			t.meta.Rebuild = true
		}
	}
	if r.reset == 0 || named {
		return nil
	}
	note := &Event{Author: e.Author, Seq: e.Seq, Lamport: e.Lamport, TsMs: e.TsMs, Lane: e.Lane,
		Body: encodeBody(&MsgBody{Type: MsgTypeSystem, Text: takeoverText, Metadata: TakeoverMetadata})}
	var unused []byte // the stored record is not the message's to rewrite
	return t.applyMsg(note, idHex, peerHex(r.author), false, &unused)
}
