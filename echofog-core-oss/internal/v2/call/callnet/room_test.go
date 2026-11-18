package callnet

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// roomLink is a link whose paths carry room bytes of payload (a noise3 path carries less than the
// 1232-byte floor of the specification).
type roomLink struct {
	*fakeLink
	room atomic.Int64
}

func newRoomLink(room int) *roomLink {
	l := &roomLink{fakeLink: &fakeLink{kinds: map[mux.PathKind]int{mux.PathDirect: 1}}}
	l.room.Store(int64(room))
	return l
}

func (l *roomLink) MaxDatagramVia(_ mux.PathKind, _ uint64) int { return int(l.room.Load()) }

type roomLinks map[[32]byte]route.Link

func (l roomLinks) Link(d [32]byte) (route.Link, bool) { f, ok := l[d]; return f, ok }

func roomTransport(l roomLinks, now func() time.Time) *Transport {
	return New(Config{Links: l, Signals: &signalLog{}, Now: now})
}

// A frame larger than the room of the path is refused with ErrDatagramTooLarge before it is sent, and
// counted: it is not handed to a carrier that would lose it (STREAM-FIX-1, finding F1).
func TestAFrameOverThePathRoomIsRefusedAndCounted(t *testing.T) {
	l := newRoomLink(1060)
	tr := roomTransport(roomLinks{dev(2): l}, nil)
	if err := tr.SendUnreliableFrame(dev(2), transport.MediaVideo, make([]byte, 1060)); err != nil {
		t.Fatalf("a frame of the room: %v", err)
	}
	if err := tr.SendUnreliableFrame(dev(2), transport.MediaVideo, make([]byte, 1061)); !errors.Is(err, transport.ErrDatagramTooLarge) {
		t.Fatalf("a frame over the room: %v, want ErrDatagramTooLarge", err)
	}
	if got := tr.Stats().SendTooLarge; got != 1 {
		t.Fatalf("SendTooLarge = %d, want 1", got)
	}
	if len(l.out) != 1 {
		t.Fatalf("%d datagrams reached the link, want 1", len(l.out))
	}
}

// The floor the call layer cuts its fragments to is the lowest room of the paths it sends on, never
// above the 1232 of the specification.
func TestTheFloorIsTheLowestRoomOfThePathsInUse(t *testing.T) {
	tr := roomTransport(roomLinks{dev(2): newRoomLink(1452), dev(3): newRoomLink(1100), dev(4): newRoomLink(1060)}, nil)
	if got := tr.DatagramFloor(); got != MaxDatagram {
		t.Fatalf("floor before any send = %d, want %d", got, MaxDatagram)
	}
	for _, d := range []byte{2, 3} {
		if err := tr.SendUnreliableFrame(dev(d), transport.MediaVideo, []byte("v")); err != nil {
			t.Fatal(err)
		}
	}
	if got := tr.DatagramFloor(); got != 1100 {
		t.Fatalf("floor with rooms 1452 and 1100 = %d, want 1100", got)
	}
	if err := tr.SendUnreliableFrame(dev(4), transport.MediaVideo, []byte("v")); err != nil {
		t.Fatal(err)
	}
	if got := tr.DatagramFloor(); got != 1060 {
		t.Fatalf("floor with a path of 1060 = %d, want 1060", got)
	}
}

// A path that has not been sent on for a while no longer lowers the floor.
func TestAPathThatWentQuietNoLongerLowersTheFloor(t *testing.T) {
	now := time.Unix(1000, 0)
	tr := roomTransport(roomLinks{dev(2): newRoomLink(1060), dev(3): newRoomLink(1232)}, func() time.Time { return now })
	_ = tr.SendUnreliableFrame(dev(2), transport.MediaVideo, []byte("v"))
	now = now.Add(20 * time.Second)
	_ = tr.SendUnreliableFrame(dev(3), transport.MediaVideo, []byte("v"))
	if got := tr.DatagramFloor(); got != 1060 {
		t.Fatalf("floor while the narrow path is recent = %d, want 1060", got)
	}
	now = now.Add(20 * time.Second) // the narrow one was last used 40 s ago
	_ = tr.SendUnreliableFrame(dev(3), transport.MediaVideo, []byte("v"))
	if got := tr.DatagramFloor(); got != 1232 {
		t.Fatalf("floor after the narrow path went quiet = %d, want 1232", got)
	}
}

// A path that reports a tiny room (the peer can only lower it) cannot push the floor so low that
// every unit is cut into many fragments: below MinMediaDatagram the path carries no media datagrams,
// every frame is refused, and the floor stays at the minimum.
func TestATinyRoomCannotCutTheFloorBelowTheMinimum(t *testing.T) {
	tr := roomTransport(roomLinks{dev(2): newRoomLink(100)}, nil)
	if err := tr.SendUnreliableFrame(dev(2), transport.MediaVideo, []byte("v")); !errors.Is(err, transport.ErrDatagramTooLarge) {
		t.Fatalf("a frame on a path of room 100: %v, want ErrDatagramTooLarge", err)
	}
	if got := tr.DatagramFloor(); got != MinMediaDatagram {
		t.Fatalf("floor = %d, want the minimum %d", got, MinMediaDatagram)
	}
}

// The room is asked for the path kind the call route picks.
func TestTheRoomIsOfThePathKindTheRoutePicks(t *testing.T) {
	l := newRoomLink(1060)
	if _, ok := route.Link(l).(interface {
		MaxDatagramVia(mux.PathKind, uint64) int
	}); !ok {
		t.Fatal("test link has no room")
	}
	got, ok := route.Room(route.Auto, l, frame.DgramCallVideo)
	if !ok || got != 1060 {
		t.Fatalf("Room = %d %v, want 1060 true", got, ok)
	}
	if _, ok := route.Room(route.Auto, l.fakeLink, frame.DgramCallVideo); ok {
		t.Fatal("a link that cannot tell its room must give ok = false")
	}
}
