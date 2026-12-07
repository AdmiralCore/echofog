package objects

// Which device list of an account a reader takes (objects.md §6). Every device of an account holds the account key, so a
// list also names the device that signed it, and carries the chain of changes of the primary device: a reader that
// missed lists follows the chain from the primary device it knows.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// Kinds of a chain entry.
const (
	ChainHandover = 1
	ChainTakeover = 2
)

// MaxChain is how many changes of the primary device a list carries.
const MaxChain = 32

// ErrListRefused is a list that may not replace the one a reader holds; the text says why.
var ErrListRefused = errors.New("objects: device list refused")

func refused(why string) error { return fmt.Errorf("%w: %s", ErrListRefused, why) }

// ChainSignedBytes is what the device of a chain entry signs: from for a handover, to for a takeover.
func ChainSignedBytes(account [32]byte, e *pb.ChainEntry) []byte {
	out := append([]byte("echofog/devices/2/chain\x00"), account[:]...)
	out = append(out, byte(e.GetKind()))
	out = binary.BigEndian.AppendUint64(out, e.GetSeq())
	out = append(append(out, byte(len(e.GetFrom()))), e.GetFrom()...)
	return append(append(out, byte(len(e.GetTo()))), e.GetTo()...)
}

// DeviceListByBytes is what the device that signs a list signs: the account, the number, the term and the body without
// by_sig. The account key signs the whole, by_sig included.
func DeviceListByBytes(account [32]byte, seq, notAfter uint64, body *pb.DeviceList) ([]byte, error) {
	b := proto.Clone(body).(*pb.DeviceList)
	b.BySig = nil
	enc, err := Marshal(b)
	if err != nil {
		return nil, err
	}
	out := append([]byte("echofog/devices/2/by\x00"), account[:]...)
	out = binary.BigEndian.AppendUint64(out, seq)
	out = binary.BigEndian.AppendUint64(out, notAfter)
	return append(out, enc...), nil
}

func deviceSigned(key, msg, sig []byte) bool {
	k, err := keys.Parse(key)
	return err == nil && keys.Verify(k, msg, sig) == nil
}

// verifySigned checks what a list with a signing device carries. A list without one is that of an account with a single
// device that never changed (a server), or what a device the account's list does not hold puts into its cards: it has no
// chain, and any signed list replaces it.
func verifySigned(dl *DeviceList) error {
	b := dl.Body
	if len(b.GetBy()) == 0 { // a list on the way to being signed, too: such a one has no chain yet
		if len(b.GetBySig()) != 0 || len(b.GetChain()) != 0 {
			return invalid("chain in a list no device signed")
		}
		return nil
	}
	msg, err := DeviceListByBytes(dl.NodeID, dl.Env.Seq, dl.Env.NotAfter, b)
	if err != nil {
		return err
	}
	if !deviceSigned(b.GetBy(), msg, b.GetBySig()) {
		return invalid("signature of the signing device")
	}
	if len(b.GetChain()) > MaxChain {
		return invalid("%d chain entries", len(b.GetChain()))
	}
	var last, takeover uint64
	for i, e := range b.GetChain() {
		signer := e.GetFrom()
		switch e.GetKind() {
		case ChainHandover:
		case ChainTakeover:
			signer, takeover = e.GetTo(), e.GetSeq()
		default:
			return invalid("chain entry %d: kind %d", i, e.GetKind())
		}
		if e.GetSeq() <= last || e.GetSeq() > dl.Env.Seq {
			return invalid("chain entry %d: out of order", i)
		}
		last = e.GetSeq()
		if !deviceSigned(signer, ChainSignedBytes(dl.NodeID, e), e.GetSig()) {
			return invalid("chain entry %d: signature", i)
		}
	}
	if takeover != b.GetResetSeq() {
		return invalid("reset_seq is not the last takeover")
	}
	primaries := 0
	for _, d := range dl.Devices() {
		if d.GetFlags()&DevicePrimary != 0 {
			primaries++
		}
	}
	if primaries != 1 {
		return invalid("%d primary devices", primaries)
	}
	return nil
}

// By is the device key that signed the list beside the account key; nil: none.
func (dl *DeviceList) By() keys.AKey {
	k, err := keys.Parse(dl.Body.GetBy())
	if err != nil {
		return nil
	}
	return k
}

// Primary is the key of the primary device; nil: the list flags none.
func (dl *DeviceList) Primary() []byte {
	for _, d := range dl.Devices() {
		if d.GetFlags()&DevicePrimary != 0 {
			return d.GetKey()
		}
	}
	return nil
}

func (dl *DeviceList) entry(key []byte) *pb.Device {
	for _, d := range dl.Devices() {
		if bytes.Equal(d.GetKey(), key) {
			return d
		}
	}
	return nil
}

// order is where a list stands: the takeover it comes after, then its number. A list no device signed settles no takeover.
func (dl *DeviceList) order() (reset, seq uint64) {
	if dl.By() != nil {
		reset = dl.ResetSeq()
	}
	return reset, dl.Env.Seq
}

// Newer reports whether dl is after have: a later takeover wins whatever the numbers say, the number decides between
// lists after the same one (objects.md §6).
func (dl *DeviceList) Newer(have *DeviceList) bool {
	reset, seq := dl.order()
	haveReset, haveSeq := have.order()
	if reset != haveReset {
		return reset > haveReset
	}
	return seq > haveSeq
}

// Follows reports whether next may replace have (nil: the account is met for the first time) at a reader that has seen
// the devices gone removed (by key; the removals of every list it accepted). Equal numbers are for the caller.
func (next *DeviceList) Follows(have *DeviceList, gone map[string]bool) error {
	by := []byte(next.By())
	for _, d := range next.Devices() {
		if gone[string(d.GetKey())] {
			return refused("a removed device is listed")
		}
	}
	if by == nil {
		if have != nil && have.By() != nil {
			return refused("no signing device")
		}
		return nil
	}
	if gone[string(by)] || next.IsRevoked(keys.AKey(by)) {
		return refused("signed by a removed device")
	}
	firstMeeting := func() error {
		if !bytes.Equal(next.Primary(), by) {
			return refused("not signed by its primary device")
		}
		return nil
	}
	if have == nil || have.By() == nil { // a list no device signed settles nothing
		return firstMeeting()
	}
	if next.ResetSeq() < have.ResetSeq() {
		return refused("older than the last takeover")
	}
	if !next.Newer(have) {
		return refused("not newer")
	}
	chain := next.Body.GetChain()
	// from the last takeover the reader has not seen, otherwise from the primary device it knows
	primary, after, start := have.Primary(), have.Env.Seq, 0
	taker := []byte(nil)
	for i, e := range chain {
		if e.GetKind() == ChainTakeover && e.GetSeq() > have.ResetSeq() {
			primary, after, start, taker = e.GetTo(), e.GetSeq(), i+1, e.GetTo()
		}
	}
	for _, d := range next.Devices() {
		old := have.entry(d.GetKey())
		if old == nil {
			continue
		}
		if old.GetAddedSeq() != 0 && old.GetAddedSeq() != d.GetAddedSeq() {
			return refused("added_seq changed")
		}
		if old.GetLane() != 0 && old.GetLane() != d.GetLane() && !bytes.Equal(d.GetKey(), taker) {
			return refused("lane changed")
		}
	}
	broken := false
	var handed *pb.ChainEntry // the handover this very list makes
	for _, e := range chain[start:] {
		if e.GetKind() != ChainHandover || e.GetSeq() <= after {
			continue
		}
		if !bytes.Equal(e.GetFrom(), primary) {
			broken = true
			break
		}
		primary = e.GetTo()
		if e.GetSeq() == next.Env.Seq {
			handed = e
		}
	}
	if broken {
		if len(chain) < MaxChain {
			return refused("the chain does not start at the primary device known")
		}
		return firstMeeting() // the chain was cut short before what the reader knows
	}
	if !bytes.Equal(next.Primary(), primary) {
		return refused("the primary device changed without a chain entry")
	}
	if !bytes.Equal(by, primary) && (handed == nil || !bytes.Equal(by, handed.GetFrom())) {
		return refused("not signed by the primary device")
	}
	return nil
}

// leftOut are the devices of have that the takeover of next removes without naming them: listed before it, not in it.
func leftOut(have, next *DeviceList) (out [][]byte) {
	for _, d := range have.Devices() {
		if next.entry(d.GetKey()) == nil && d.GetAddedSeq() < next.ResetSeq() {
			out = append(out, d.GetKey())
		}
	}
	return out
}

// Gone returns gone with the removals of the list added.
func (dl *DeviceList) Gone(gone map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range gone {
		out[k] = true
	}
	for _, k := range dl.Revoked() {
		out[string(k)] = true
	}
	return out
}

// TrimChain keeps the last MaxChain entries and, whatever its age, the last takeover.
func TrimChain(chain []*pb.ChainEntry) []*pb.ChainEntry {
	if len(chain) <= MaxChain {
		return chain
	}
	cut := chain[len(chain)-MaxChain:]
	last := -1
	for i, e := range chain {
		if e.GetKind() == ChainTakeover {
			last = i
		}
	}
	if last >= 0 && last < len(chain)-MaxChain {
		cut = append([]*pb.ChainEntry{chain[last]}, cut[1:]...)
	}
	return slices.Clone(cut)
}
