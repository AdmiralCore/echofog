package v2api

import (
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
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
