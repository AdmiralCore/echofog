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

// A device writes in the lane the account's list gives it, never goes back to lane 0, drops a number the list has since
// given to another device, and does not write while it is one of several with no number.
func TestADevicesLane(t *testing.T) {
	kv := laneKV{m: map[string][]byte{}}
	role := identity.Role{Primary: true, Writer: true, Listed: true, Devices: 1}
	lane := deviceLane(kv, func() identity.Role { return role })
	check := func(step string, want []byte, writes bool) {
		t.Helper()
		got, ok := lane()
		if string(got) != string(want) || ok != writes {
			t.Fatalf("%s: lane %x, writes %v", step, got, ok)
		}
	}
	check("alone", nil, true)
	role = identity.Role{Primary: true, Writer: true, Listed: true, Devices: 2, Lane: 1, Taken: 1 << 2}
	check("numbered", []byte{1}, true)
	role = identity.Role{Primary: true, Writer: true, Listed: true, Devices: 1}
	check("the list names it alone again", []byte{1}, true)
	lane = deviceLane(kv, func() identity.Role { return role })
	check("after a restart", []byte{1}, true)
	role = identity.Role{Listed: true, Devices: 2, Taken: 1 << 2}
	check("listed without a number", []byte{1}, true)
	role = identity.Role{Listed: true, Devices: 2, Taken: 1 << 1}
	check("its number given to another", nil, false)
	role = identity.Role{Listed: true, Devices: 2, Lane: 5, Taken: 1 << 1}
	check("given a new one", []byte{5}, true)
	role = identity.Role{Devices: 2, Taken: 1 << 1}
	check("off the list", nil, false)

	// a second device that never had a number does not write in lane 0
	fresh := deviceLane(laneKV{m: map[string][]byte{}}, func() identity.Role { return identity.Role{Listed: true, Devices: 2} })
	if got, ok := fresh(); got != nil || ok {
		t.Fatalf("an unnumbered second device: %x %v", got, ok)
	}
}

// The log writes in the device's lane and refuses a device the list does not hold.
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
	role := identity.Role{Listed: true, Devices: 2, Lane: 2} // a linked device, not the primary one
	wireDevices(log, laneKV{m: map[string][]byte{}}, func() identity.Role { return role })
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
		if e, err := write(); err != nil || string(e.Lane) != "\x02" {
			t.Fatalf("%+v: %v %v", r, e, err)
		}
	}
	role = identity.Role{Devices: 2, Taken: 1 << 2}
	if _, err := write(); !errors.Is(err, convlog.ErrReadOnlyDevice) {
		t.Fatalf("a device off the list wrote: %v", err)
	}
}
