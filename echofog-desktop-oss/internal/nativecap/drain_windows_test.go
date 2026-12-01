//go:build windows

package nativecap

import (
	"testing"
	"unsafe"
)

// CAPTURE-FIX-2 (P3): next() takes every frame waiting in the pool (up to three per
// FrameArrived), and the capture count has to grow by that many, not by one per event.
func TestDrainPoolCountsEveryFrameItTook(t *testing.T) {
	frames := make([]byte, 3)
	waiting := 3
	var taken, released int
	n, resized, err := drainPool(func() (unsafe.Pointer, error) {
		if waiting == 0 {
			return nil, nil
		}
		waiting--
		return unsafe.Pointer(&frames[waiting]), nil
	}, func(unsafe.Pointer) (bool, bool, error) {
		taken++
		return true, false, nil
	}, func(unsafe.Pointer) { released++ })
	if err != nil || resized {
		t.Fatalf("err %v resized %v", err, resized)
	}
	if n != 3 || taken != 3 || released != 3 {
		t.Fatalf("took %d frames of 3 (take %d, release %d)", n, taken, released)
	}
}

// A frame the capture drops (a size change, a stale pool) is not a captured frame.
func TestDrainPoolDoesNotCountDroppedFrames(t *testing.T) {
	var b byte
	waiting := 3
	i := 0
	n, resized, _ := drainPool(func() (unsafe.Pointer, error) {
		if waiting == 0 {
			return nil, nil
		}
		waiting--
		return unsafe.Pointer(&b), nil
	}, func(unsafe.Pointer) (bool, bool, error) {
		i++
		return i == 3, i == 1, nil // the first one resized the pool, the last one was copied
	}, func(unsafe.Pointer) {})
	if n != 1 || !resized {
		t.Fatalf("n %d resized %v, want 1 true", n, resized)
	}
}
