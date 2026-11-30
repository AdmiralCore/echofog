package node

import (
	"bytes"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/clock"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/punch"
	"github.com/echofog/echofog-core/internal/v2/secret"
	"github.com/echofog/echofog-core/internal/v2/session"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// reachTestRuntime is a runtime with only what the grant rules need.
func reachTestRuntime(t *testing.T) *Runtime {
	t.Helper()
	acc, err := identity.FromMnemonic("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	if err != nil {
		t.Fatal(err)
	}
	dev, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	key := secret.New(bytes.Repeat([]byte{5}, 32))
	st, err := store.Open(store.Options{Dir: t.TempDir(), Key: key})
	if err != nil {
		t.Fatal(err)
	}
	clk, err := clock.New(clock.Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = st.Close()
		acc.Destroy()
		dev.Destroy()
		key.Destroy()
	})
	r := &Runtime{cfg: Config{Account: acc, Device: dev, Store: st}, clock: clk, admitted: map[*session.Established]admission{}}
	if err := r.openReachStore(); err != nil {
		t.Fatal(err)
	}
	return r
}

// dialedWithPass is a session this node opened with a pass to the device.
func dialedWithPass(r *Runtime, device byte) *session.Established {
	return &session.Established{Session: &mux.Session{}, Role: session.RoleInitiator,
		Peer:  &handshake.CardInfo{DeviceID: [32]byte{device}, NodeID: [32]byte{device, 1}},
		Local: session.LocalIdentity{Device: r.cfg.Device, AccessSecret: bytes.Repeat([]byte{9}, 16)}}
}

func grantFrame(secretByte byte, notAfter time.Time) frame.Frame {
	g := frame.PassGrant{Secret: bytes.Repeat([]byte{secretByte}, 16), NotAfter: uint64(notAfter.Unix())}
	return frame.Frame{Type: frame.TypePassGrant, Flags: frame.FlagIgnorable, Payload: g.Append(nil)}
}

func TestReachGrantIsTakenOnlyOnAPassSession(t *testing.T) {
	r := reachTestRuntime(t)
	soon := time.Now().Add(24 * time.Hour)

	for name, make := range map[string]func(*session.Established){
		"no pass":                     func(e *session.Established) { e.Local.AccessSecret = nil },
		"a throwaway identity":        func(e *session.Established) { e.Local.Throwaway = true },
		"an identity of another kind": func(e *session.Established) { e.Local.Device = nil },
		"answered, but no pass booked": func(e *session.Established) {
			e.Role, e.Access = session.RoleResponder, &handshake.AccessInfo{}
		},
	} {
		est := dialedWithPass(r, 1)
		make(est)
		r.acceptGrant(est, grantFrame(1, soon))
		if r.reachSecret([32]byte{1}) != nil {
			t.Fatalf("a grant was taken on %s", name)
		}
	}

	est := dialedWithPass(r, 2)
	r.acceptGrant(est, grantFrame(2, soon))
	if !bytes.Equal(r.reachSecret([32]byte{2}), bytes.Repeat([]byte{2}, 16)) {
		t.Fatal("the grant of a pass session is not kept under the device of the session")
	}
	// one grant per session per minute
	r.acceptGrant(est, grantFrame(3, soon))
	if !bytes.Equal(r.reachSecret([32]byte{2}), bytes.Repeat([]byte{2}, 16)) {
		t.Fatal("a second grant within a minute replaced the first")
	}
}

func TestReachGrantTerm(t *testing.T) {
	r := reachTestRuntime(t)
	for name, at := range map[string]time.Time{
		"past":            time.Now().Add(-time.Minute),
		"over a year off": time.Now().Add(access.MaxPersonalTTL + time.Hour),
	} {
		r.acceptGrant(dialedWithPass(r, 4), grantFrame(4, at))
		if r.reachSecret([32]byte{4}) != nil {
			t.Fatalf("a grant with a term in the %s was taken", name)
		}
	}
	r.acceptGrant(dialedWithPass(r, 5), frame.Frame{Type: frame.TypePassGrant, Payload: []byte{1, 2, 3}})
	if r.reachSecret([32]byte{5}) != nil {
		t.Fatal("a damaged grant was taken")
	}
}

func TestReachStoreForgetsAnAccount(t *testing.T) {
	r := reachTestRuntime(t)
	soon := time.Now().Add(time.Hour)
	r.acceptGrant(dialedWithPass(r, 6), grantFrame(6, soon))
	r.acceptGrant(dialedWithPass(r, 7), grantFrame(7, soon))
	if err := r.reach.store.forgetNode([32]byte{6, 1}); err != nil {
		t.Fatal(err)
	}
	if r.reachSecret([32]byte{6}) != nil || r.reachSecret([32]byte{7}) == nil {
		t.Fatal("forgetting an account drops its devices and nothing else")
	}
}

// INCOMING is answered only for a rendezvous ID of a pass that is active now.
func TestReachIncomingTarget(t *testing.T) {
	s := bytes.Repeat([]byte{8}, 16)
	noon := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	night := time.Date(2026, 12, 1, 1, 59, 0, 0, time.UTC)
	active := []access.Info{{Kind: access.Personal, State: access.Active, Secret: s}}
	id := func(at time.Time, delta int) []byte {
		v := punch.RendezvousID(s, punch.Day(at)+uint32(delta))
		return v[:]
	}
	for _, c := range []struct {
		name   string
		passes []access.Info
		target []byte
		now    time.Time
		want   bool
	}{
		{"today", active, id(noon, 0), noon, true},
		{"tomorrow", active, id(noon, 1), noon, true},
		{"yesterday after two", active, id(noon, -1), noon, false},
		{"yesterday in the first two hours", active, id(night, -1), night, true},
		{"the day after tomorrow", active, id(noon, 2), noon, false},
		{"a node ID", active, bytes.Repeat([]byte{1}, 32), noon, false},
		{"a short target", active, id(noon, 0)[:31], noon, false},
		{"a revoked pass", []access.Info{{State: access.Revoked, Secret: s}}, id(noon, 0), noon, false},
		{"an expired pass", []access.Info{{State: access.Expired, Secret: s}}, id(noon, 0), noon, false},
		{"no pass", nil, id(noon, 0), noon, false},
	} {
		if _, ok := ownRendezvous(c.passes, c.target, c.now); ok != c.want {
			t.Errorf("%s: answered %v", c.name, ok)
		}
	}
}

func TestReachCircuitLimitsPerID(t *testing.T) {
	c := newRelayClient(nil)
	id := [32]byte{1}
	_, first, _ := c.takeCircuit(id, false)
	if ok, _, _ := c.takeCircuit(id, false); !ok {
		t.Fatal("the second handshake on an ID")
	}
	if ok, _, _ := c.takeCircuit(id, false); ok {
		t.Fatal("a third handshake on one ID at once")
	}
	first()
	if ok, _, _ := c.takeCircuit(id, false); !ok {
		t.Fatal("a finished handshake frees the place")
	}

	inv := [32]byte{2}
	var closers []func()
	for i := 0; i < maxCircuitsPerInvite; i++ {
		ok, shaken, closed := c.takeCircuit(inv, true)
		if !ok {
			t.Fatalf("circuit %d of an invitation", i)
		}
		shaken()
		closers = append(closers, closed)
	}
	if ok, _, _ := c.takeCircuit(inv, true); ok {
		t.Fatal("a fifth circuit on one invitation ID")
	}
	closers[0]()
	closers[0]()
	if ok, shaken, _ := c.takeCircuit(inv, true); !ok {
		t.Fatal("a closed circuit frees one place")
	} else {
		shaken()
	}
	if ok, _, _ := c.takeCircuit(inv, true); ok {
		t.Fatal("closing twice freed two places")
	}
}
