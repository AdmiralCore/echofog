//go:build windows

package nativecap

import (
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// CAPTURE-FIX-3c item 1: the output side does not wait forever for a completion event: a lost device or a reset driver
// must not hang the end of a stream, so the wait gives up once the encoder is stopping.
func TestWaitCompletionGivesUpWhenStopping(t *testing.T) {
	ev, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(ev)
	calls := 0
	stop := func() bool { calls++; return calls >= 2 }
	start := time.Now()
	if waitCompletionEvent(ev, stop) {
		t.Fatal("an event that is never set reported completion")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("the wait took %v after the stop", time.Since(start))
	}
}

func TestWaitCompletionReturnsWhenTheEventIsSet(t *testing.T) {
	ev, err := windows.CreateEvent(nil, 0, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(ev)
	if err := windows.SetEvent(ev); err != nil {
		t.Fatal(err)
	}
	if !waitCompletionEvent(ev, func() bool { return false }) {
		t.Fatal("a set event did not report completion")
	}
}

// CAPTURE-FIX-3c item 3: where the driver refuses asynchronous encoding the session is made synchronously, and the
// reason the driver gave is kept on the encoder (it is what the stream log shows).
func TestAsyncRefusedFallsBackToSyncWithTheReason(t *testing.T) {
	t.Setenv("ECHOFOG_NV_ASYNC", "")
	oldOpen := nvOpen
	t.Cleanup(func() { nvOpen = oldOpen })
	var asked []bool
	nvOpen = func(_ *device, _, _, _, _, _ int, _ func(encodedFrame), async bool) (*nvEncoder, error) {
		asked = append(asked, async)
		if async {
			return nil, errors.New("driver refuses asynchronous encoding")
		}
		return &nvEncoder{}, nil
	}
	e, err := newNvEncoder(nil, 1280, 720, 60, 8000, 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || !asked[0] || asked[1] {
		t.Fatalf("the sessions asked for %v, want asynchronous then synchronous", asked)
	}
	if !strings.Contains(e.asyncNote, "driver refuses asynchronous encoding") {
		t.Fatalf("the reason is not kept: %q", e.asyncNote)
	}
}
