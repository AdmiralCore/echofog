package app_test

import (
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

type ringSent struct {
	mu  sync.Mutex
	all []*chatpb.CallSignal
}

func (s *ringSent) send(_ [32]byte, c *chatpb.CallSignal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = append(s.all, c)
	return nil
}

func (s *ringSent) last() *chatpb.CallSignal {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all[len(s.all)-1]
}

func testRing(t *testing.T, device byte, sent *ringSent) (*app.Ring, func() []app.CallState) {
	t.Helper()
	never := func(time.Duration) <-chan time.Time { return make(chan time.Time) }
	r := app.NewRing(app.RingConfig{Send: sent.send, Coordinator: [32]byte{device}, Now: func() time.Time { return testNow },
		After: never, RingAfter: never, Mutual: func([32]byte) bool { return true }})
	t.Cleanup(r.Close)
	var mu sync.Mutex
	var seen []app.CallState
	r.Subscribe(func(e app.CallEvent) { mu.Lock(); defer mu.Unlock(); seen = append(seen, e.State) })
	return r, func() []app.CallState { mu.Lock(); defer mu.Unlock(); return append([]app.CallState(nil), seen...) }
}

// The caller goes on with the device that answered and takes the call back from the others, saying which one has it.
func TestTheCallerTellsTheOtherDevicesWhichOneAnswered(t *testing.T) {
	for _, kind := range []chatpb.CallKind{chatpb.CallKind_CALL_KIND_ACCEPT, chatpb.CallKind_CALL_KIND_DECLINE} {
		sent := &ringSent{}
		r, _ := testRing(t, 1, sent)
		peer, dev := [32]byte{9}, [32]byte{7}
		id, err := r.Start(peer)
		if err != nil {
			t.Fatal(err)
		}
		r.HandleFrom(peer, dev, &chatpb.CallSignal{CallId: id, Kind: kind}, testNow)
		c := sent.last()
		if c.GetKind() != chatpb.CallKind_CALL_KIND_CANCEL || string(c.GetAnsweredBy()) != string(dev[:]) {
			t.Fatalf("after %v: %v", kind, c)
		}
		n := len(sent.all)
		r.HandleFrom(peer, [32]byte{8}, &chatpb.CallSignal{CallId: id, Kind: chatpb.CallKind_CALL_KIND_ACCEPT}, testNow)
		if len(sent.all) != n {
			t.Fatal("a second answer was taken")
		}
	}
}

// A cancel that names another device is no missed call; the device it names keeps its call.
func TestACancelNamingTheDeviceThatAnswered(t *testing.T) {
	peer := [32]byte{9}
	invite := &chatpb.CallSignal{CallId: "call_x", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}
	cancelBy := func(d byte) *chatpb.CallSignal {
		by := [32]byte{d}
		return &chatpb.CallSignal{CallId: "call_x", Kind: chatpb.CallKind_CALL_KIND_CANCEL, AnsweredBy: by[:]}
	}
	for _, tc := range []struct {
		name   string
		answer bool
		by     byte
		want   []app.CallState
	}{
		{"still ringing", false, 7, []app.CallState{app.CallIncoming, app.CallElsewhere}},
		{"answered here", true, 2, []app.CallState{app.CallIncoming}},
		{"answered here, the caller took another", true, 7, []app.CallState{app.CallIncoming, app.CallElsewhere}},
	} {
		r, seen := testRing(t, 2, &ringSent{})
		r.Handle(peer, invite, testNow)
		if tc.answer {
			if _, err := r.Accept("call_x"); err != nil {
				t.Fatal(err)
			}
		}
		r.Handle(peer, cancelBy(tc.by), testNow)
		if got := seen(); len(got) != len(tc.want) || got[len(got)-1] != tc.want[len(tc.want)-1] {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A caller with an old list reaches one device: that one passes the invitation to the others of its account.
func TestAnInvitationThatReachedOneDeviceRingsOnTheOthers(t *testing.T) {
	p := newOwnPair(t)
	var mu sync.Mutex
	var seen []app.CallState
	p.a2.app.Ring().Subscribe(func(e app.CallEvent) { mu.Lock(); defer mu.Unlock(); seen = append(seen, e.State) })
	invite := &chatpb.CallSignal{CallId: "call_one", Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}
	p.a.app.Ring().Handle(p.b.node, invite, testNow)
	rung := func() []app.CallState { mu.Lock(); defer mu.Unlock(); return append([]app.CallState(nil), seen...) }
	if got := rung(); len(got) != 1 || got[0] != app.CallIncoming {
		t.Fatalf("on the other device: %v", got)
	}
	p.a2.app.Ring().Handle(p.b.node, invite, testNow) // it may come from the caller too: still one ring
	if got := rung(); len(got) != 1 {
		t.Fatalf("after a repeat: %v", got)
	}
	if err := p.a.app.Ring().Decline("call_one"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[1] != app.CallElsewhere {
		t.Fatalf("after the refusal: %v", seen)
	}
}
