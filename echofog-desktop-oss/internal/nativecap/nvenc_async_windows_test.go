//go:build windows

package nativecap

import (
	"testing"
	"time"
)

// CAPTURE-FIX-3b: the direct NVENC session encodes asynchronously by default (enableEncodeAsync=1 with a completion
// event per output buffer), so a frame's submit does not hold the stream's loop for the encoder's work. Where the
// driver refuses it the session is made synchronously and the reason is kept. Skips without an NVIDIA adapter.
func TestNvEncoderAsyncIsUsedWhereTheDriverAllowsIt(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	d, err := newDevice()
	if err != nil {
		t.Skip(err)
	}
	defer d.close()
	e, err := newNvEncoder(d, 1280, 720, 60, 8000, 3, func(encodedFrame) {})
	if err != nil {
		t.Skip("no NVENC: ", err)
	}
	defer e.close()
	if !e.async {
		t.Fatalf("the session is synchronous (%s): the driver refused async, or it is switched off with ECHOFOG_NV_ASYNC=0", e.asyncNote)
	}
	if len(e.events) != nvOutputBuffers {
		t.Fatalf("completion events %d, want one per output buffer (%d)", len(e.events), nvOutputBuffers)
	}
	_ = time.Second
}
