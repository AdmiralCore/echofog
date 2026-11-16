package callnet

import (
	"errors"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

func whisperDatagram() []byte {
	b := make([]byte, 150)
	b[0] = 2
	return b
}

// R30: a whisper is sent on the path kind call_route allows, and on no other.
func TestWhisperSendFollowsCallRoute(t *testing.T) {
	cases := []struct {
		name  string
		route route.Route
		kinds map[mux.PathKind]int
		want  mux.PathKind
		fail  bool
	}{
		{"auto prefers direct", route.Auto, map[mux.PathKind]int{mux.PathDirect: 1, mux.PathRelay: 1}, mux.PathDirect, false},
		{"auto falls to relay only when there is no direct", route.Auto, map[mux.PathKind]int{mux.PathRelay: 1}, mux.PathRelay, false},
		{"relay refuses a direct path, no fallback", route.Relay, map[mux.PathKind]int{mux.PathDirect: 1}, 0, true},
		{"relay takes the circuit even beside a direct path", route.Relay, map[mux.PathKind]int{mux.PathDirect: 1, mux.PathRelay: 1}, mux.PathRelay, false},
		{"direct refuses a relay path, no fallback", route.Direct, map[mux.PathKind]int{mux.PathRelay: 1}, 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := &fakeLink{kinds: c.kinds}
			tr, _ := newT(links{dev(7): l}, c.route)
			err := tr.SendWhisper(dev(7), whisperDatagram())
			if c.fail {
				if !errors.Is(err, route.ErrNoPath) {
					t.Fatalf("err = %v, want ErrNoPath", err)
				}
				if len(l.out) != 0 {
					t.Fatal("a whisper was sent on a path kind the route forbids")
				}
				return
			}
			if err != nil {
				t.Fatalf("SendWhisper: %v", err)
			}
			if len(l.out) != 1 || l.out[0].kind != c.want || l.out[0].typ != frame.DgramCallWhisper || len(l.out[0].data) != 150 {
				t.Fatalf("sent = %+v, want one 150-byte CALL_WHISPER on kind %v", l.out, c.want)
			}
		})
	}
}

func TestWhisperSendNeedsALinkAndTheRightSize(t *testing.T) {
	tr, _ := newT(links{}, route.Auto)
	if err := tr.SendWhisper(dev(7), whisperDatagram()); !errors.Is(err, ErrNoLink) {
		t.Fatalf("err = %v, want ErrNoLink", err)
	}
	l := &fakeLink{kinds: map[mux.PathKind]int{mux.PathDirect: 1}}
	tr, _ = newT(links{dev(7): l}, route.Auto)
	if err := tr.SendWhisper(dev(7), make([]byte, 149)); err == nil {
		t.Fatal("a 149-byte whisper datagram was sent")
	}
	if len(l.out) != 0 {
		t.Fatal("a malformed whisper datagram left")
	}
}

// R30 (receive): the path kind a whisper arrived on must be one the route allows.
func TestWhisperReceiveFollowsCallRoute(t *testing.T) {
	var got [][]byte
	var from [][32]byte
	tr, _ := newT(links{}, route.Relay)
	tr.SetWhisperHandler(func(f [32]byte, p []byte) { from = append(from, f); got = append(got, p) })

	tr.Deliver(Inbound{Device: dev(7), Type: frame.DgramCallWhisper, Payload: whisperDatagram(), Path: mux.PathDirect})
	if len(got) != 0 {
		t.Fatal("a whisper that arrived on a direct path was taken under call_route=relay")
	}
	if tr.Stats().DroppedRoute != 1 {
		t.Fatalf("DroppedRoute = %d, want 1", tr.Stats().DroppedRoute)
	}
	tr.Deliver(Inbound{Device: dev(7), Type: frame.DgramCallWhisper, Payload: whisperDatagram(), Path: mux.PathRelay})
	if len(got) != 1 || from[0] != dev(7) {
		t.Fatalf("a whisper on the relay path was not delivered: %d", len(got))
	}
}

func TestWhisperReceiveIsAdmittedLikeMedia(t *testing.T) {
	called := 0
	tr := New(Config{Links: links{}, Route: func() route.Route { return route.Auto }, Admit: func([32]byte) bool { return false }})
	tr.SetWhisperHandler(func([32]byte, []byte) { called++ })
	tr.Deliver(Inbound{Device: dev(7), Type: frame.DgramCallWhisper, Payload: whisperDatagram(), Path: mux.PathDirect})
	if called != 0 || tr.Stats().DroppedAdmit != 1 {
		t.Fatalf("a whisper from a device the room does not admit reached the handler (called=%d, admit drops=%d)", called, tr.Stats().DroppedAdmit)
	}
}

func TestWhisperWithoutHandlerIsDropped(t *testing.T) {
	tr, _ := newT(links{}, route.Auto)
	tr.Deliver(Inbound{Device: dev(7), Type: frame.DgramCallWhisper, Payload: whisperDatagram(), Path: mux.PathDirect}) // must not panic
}
