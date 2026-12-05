//go:build windows

package nativecap

import (
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The two entries of the driver's function table that recovery uses, as nvEncodeAPI.h 12.1 orders it.
const (
	stubOffGetEncodeCaps       = 64
	stubOffInvalidateRefFrames = 232
)

// stubNV stands for the driver.
var stubNV struct {
	sync.Mutex
	caps, capsStatus, status uintptr
	asked                    []uint32 // the capability asked for
	dropped                  []uint64
}

var stubCaps = syscall.NewCallback(func(_, _ uintptr, param, val *uint32) uintptr {
	stubNV.Lock()
	defer stubNV.Unlock()
	stubNV.asked = append(stubNV.asked, *(*uint32)(unsafe.Add(unsafe.Pointer(param), 4)))
	*val = uint32(stubNV.caps)
	return stubNV.capsStatus
})

var stubInvalidate = syscall.NewCallback(func(_ uintptr, ts uintptr) uintptr {
	stubNV.Lock()
	defer stubNV.Unlock()
	stubNV.dropped = append(stubNV.dropped, uint64(ts))
	return stubNV.status
})

// stubEncoderNV is an encoder with the layers given on the stub driver, which was asked what it can.
func stubEncoderNV(t *testing.T, layers int, caps, capsStatus uintptr) *nvEncoder {
	t.Helper()
	stubNV.Lock()
	stubNV.caps, stubNV.capsStatus, stubNV.status, stubNV.asked, stubNV.dropped = caps, capsStatus, 0, nil, nil
	stubNV.Unlock()
	e := &nvEncoder{layers: layers, width: 1920, height: 1080, dpb: 8, enc: unsafe.Pointer(new(int)),
		fnList: make(nvBuf, size_NV_ENCODE_API_FUNCTION_LIST)}
	e.fnList.u64(stubOffGetEncodeCaps, uint64(stubCaps))
	e.fnList.u64(stubOffInvalidateRefFrames, uint64(stubInvalidate))
	e.rfi.Store(e.queryRefSupport())
	return e
}

func stubDropped() []uint64 {
	stubNV.Lock()
	defer stubNV.Unlock()
	return slices.Clone(stubNV.dropped)
}

func TestNvencRefSupportFollowsTheDriver(t *testing.T) {
	for name, c := range map[string]struct {
		layers       int
		caps, status uintptr
		want         bool
	}{
		"the driver can":      {3, 1, 0, true},
		"it cannot":           {3, 0, 0, false},
		"the question failed": {3, 1, 8, false},
		"no layers, no marks": {1, 1, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Stream{}
			s.enc.Store(&encRef{stubEncoderNV(t, c.layers, c.caps, c.status)})
			if got := s.RefRecovery(); got != c.want {
				t.Fatalf("RefRecovery %v, want %v", got, c.want)
			}
			stubNV.Lock()
			defer stubNV.Unlock()
			if !slices.Equal(stubNV.asked, []uint32{28}) {
				t.Fatalf("asked for the capabilities %v", stubNV.asked)
			}
		})
	}
}

// Within the window every newer picture is dropped by the time it went in with; beyond it the
// driver is not called and the caller makes a keyframe.
func TestNvencInvalidatesWithinTheWindow(t *testing.T) {
	e := stubEncoderNV(t, 3, 1, 0)
	s := &Stream{tsAt: ^uint32(0) - 5000}
	s.enc.Store(&encRef{e})
	for i := range 30 {
		e.ref.given(ptsAt(i), i == 0)
	}
	rtpOf := func(i int) uint32 { return s.tsAt + rtpTicks(ptsAt(i)) }
	if s.InvalidateRefs(rtpOf(14)) || len(stubDropped()) != 0 {
		t.Fatal("15 frames behind went to the driver")
	}
	if !s.InvalidateRefs(rtpOf(15)) {
		t.Fatal("14 frames behind refused")
	}
	var want []uint64
	for i := 16; i < 30; i++ {
		want = append(want, uint64(ptsAt(i)))
	}
	if got := stubDropped(); !slices.Equal(got, want) {
		t.Fatalf("dropped %v", got)
	}
	if m := e.ref.given(ptsAt(30), false); !m.set || m.base != ptsAt(15) {
		t.Fatalf("the next frame carries %+v", m)
	}
}

// An error of the call: the request fails, and the encoder claims no recovery any more.
func TestNvencInvalidateErrorEndsRecovery(t *testing.T) {
	e := stubEncoderNV(t, 3, 1, 0)
	s := &Stream{}
	s.enc.Store(&encRef{e})
	for i := range 10 {
		e.ref.given(ptsAt(i), i == 0)
	}
	stubNV.Lock()
	stubNV.status = 8
	stubNV.Unlock()
	if s.InvalidateRefs(rtpTicks(ptsAt(5))) {
		t.Fatal("a failed call was reported as done")
	}
	if n := len(stubDropped()); n != 1 {
		t.Fatalf("%d calls after the failure", n)
	}
	if s.RefRecovery() || s.InvalidateRefs(rtpTicks(ptsAt(8))) {
		t.Fatal("recovery still claimed")
	}
}

// An encoder that cannot (Media Foundation's) and a stream with none claim nothing.
func TestStreamWithoutRefRecovery(t *testing.T) {
	s := &Stream{}
	if s.RefRecovery() || s.InvalidateRefs(1) {
		t.Fatal("no encoder")
	}
	s.enc.Store(&encRef{&stubEncoder{name: "mf"}})
	if s.RefRecovery() || s.InvalidateRefs(1) {
		t.Fatal("Media Foundation")
	}
	closed := stubEncoderNV(t, 3, 1, 0)
	closed.ref.given(time.Millisecond, true)
	closed.closed = true
	s.enc.Store(&encRef{closed})
	if s.InvalidateRefs(rtpTicks(time.Millisecond)) || len(stubDropped()) != 0 {
		t.Fatal("a closed session was called")
	}
}

// With the layers of a running session lowered to one there is nothing a viewer could ask with.
func TestNvencRefRecoveryGoesWithTheLayers(t *testing.T) {
	e := stubEncoderNV(t, 3, 1, 0)
	e.live.Store(1)
	if e.refRecovery() || e.invalidateRefs(0, rtpTicks) {
		t.Fatal("one layer, and recovery all the same")
	}
	if len(stubDropped()) != 0 {
		t.Fatal("the driver was called")
	}
	e.live.Store(3)
	if !e.refRecovery() {
		t.Fatal("the layers are back")
	}
}

// Recovery is off unless the stream asks for it: then the driver is not even asked what it can.
func TestNvencRefRecoveryIsOffUnlessAsked(t *testing.T) {
	e := stubEncoderNV(t, 3, 1, 0)
	stubNV.Lock()
	stubNV.asked = nil
	stubNV.Unlock()
	e.rfi.Store(false)
	e.askRef(false)
	stubNV.Lock()
	asked := len(stubNV.asked)
	stubNV.Unlock()
	if e.refRecovery() || asked != 0 {
		t.Fatalf("off: recovery %v, the driver asked %d times", e.refRecovery(), asked)
	}
	e.askRef(true)
	if !e.refRecovery() {
		t.Fatal("asked for, and not on")
	}
}
