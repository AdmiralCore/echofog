package app

import (
	"errors"
	"testing"
)

type takeRuntime struct {
	revokeRuntime
	floors []uint32
}

func (r *takeRuntime) CanTakeOver() bool { return true }
func (r *takeRuntime) ResetDevicesAbove(floor uint32) error {
	r.floors = append(r.floors, floor)
	return nil
}

// 1052: taking the account over takes a proof of who holds the device, and the core asks for it.
func TestATakeoverNeedsTheOwner(t *testing.T) {
	rt := &takeRuntime{}
	wrong := errors.New("wrong password")
	auth := func(p string) error {
		if p != "right" {
			return wrong
		}
		return nil
	}
	if err := takeOverAccount(rt, nil, "right", 4); !errors.Is(err, ErrLinkOwner) {
		t.Fatalf("a host that proves nothing: %v", err)
	}
	if err := takeOverAccount(rt, auth, "no", 4); !errors.Is(err, wrong) {
		t.Fatalf("a wrong password: %v", err)
	}
	if len(rt.floors) != 0 {
		t.Fatal("the account was taken without the proof")
	}
	if err := takeOverAccount(rt, auth, "right", 4); err != nil || len(rt.floors) != 1 || rt.floors[0] != 4 {
		t.Fatalf("with the proof: %v %v", err, rt.floors)
	}
	if st := deviceStateOf(rt); !st.CanTakeOver {
		t.Fatalf("the screen is not told that it may: %+v", st)
	}
}
