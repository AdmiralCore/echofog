package v2api

import (
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/types"
)

type laneKV struct {
	node.KV
	m map[string][]byte
}

func (k laneKV) Get(key []byte) ([]byte, error) {
	if v, ok := k.m[string(key)]; ok {
		return v, nil
	}
	return nil, errors.New("not found")
}

func (k laneKV) Put(key, value []byte) error {
	k.m[string(key)] = value
	return nil
}

// A device that has written in its own lane never goes back to lane 0: the list of a second device may expire or fail to
// read and then name it alone, and two devices in lane 0 would sign two events of one number.
func TestADeviceKeepsItsLane(t *testing.T) {
	kv := laneKV{m: map[string][]byte{}}
	devices := 1
	id := [32]byte{1, 2, 3}
	lane := deviceLane(kv, func() int { return devices }, id)
	if got := lane(); got != nil {
		t.Fatalf("a lone device writes in lane %x", got)
	}
	devices = 2
	if got := lane(); string(got) != string(id[:8]) {
		t.Fatalf("lane %x", got)
	}
	devices = 1
	if got := lane(); string(got) != string(id[:8]) {
		t.Fatalf("back to lane %x", got)
	}
	// and after a restart
	if got := deviceLane(kv, func() int { return 1 }, id)(); string(got) != string(id[:8]) {
		t.Fatalf("after a restart the lane is %x", got)
	}
}

// The log writes in the device's lane, keeps it when the list comes to name this device alone, and refuses a device the
// list does not hold.
func TestTheLogWritesInTheDevicesLane(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	st := storage.NewBadgerStorage(db)
	t.Cleanup(st.Close)
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	log := convlog.New(st, pub, func(b []byte) ([]byte, error) { return ed25519.Sign(priv, b), nil })
	role := identity.Role{Listed: true, Devices: 2} // a linked device, not the primary one
	id := [32]byte{7}
	wireDevices(log, laneKV{m: map[string][]byte{}}, func() identity.Role { return role }, id)
	var self, peer types.PeerPublicKey
	copy(self[:], pub)
	peer[0] = 9
	c := convlog.DM(types.PeerPubKeyToID(self), types.PeerPubKeyToID(peer))
	write := func() (*convlog.Event, error) {
		raw, _, err := log.AppendMessage(c, "hi", 0, "", convlog.EventID{}, convlog.EventID{})
		if err != nil {
			return nil, err
		}
		e, _, err := convlog.Decode(raw)
		return e, err
	}
	for _, r := range []identity.Role{role, {Primary: true, Writer: true, Listed: true, Devices: 1}} {
		role = r
		if e, err := write(); err != nil || string(e.Lane) != string(id[:8]) {
			t.Fatalf("%+v: %v %v", r, e, err)
		}
	}
	role = identity.Role{Devices: 2}
	if _, err := write(); !errors.Is(err, convlog.ErrReadOnlyDevice) {
		t.Fatalf("a device off the list wrote: %v", err)
	}
}
