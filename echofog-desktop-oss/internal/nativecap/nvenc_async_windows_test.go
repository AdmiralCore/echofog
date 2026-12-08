//go:build windows

package nativecap

import (
	"testing"
	"time"
	"unsafe"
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

}

// CAPTURE-FIX-3b: submitting a frame does not wait for the encoder's work. The encode call of an asynchronous session
// returns at once (the frame comes out later, on its event); the synchronous one holds the caller for the encode.
// The average call time of 120 frames is measured in both modes; the asynchronous one must stay under 2 ms.
func TestNvEncoderSubmitDoesNotWaitForTheEncode(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	d, err := newDevice()
	if err != nil {
		t.Skip(err)
	}
	defer d.close()
	avg := func(async bool) time.Duration {
		e, err := newNvEncoderMode(d, 1280, 720, 120, 8000, 3, func(encodedFrame) {}, async)
		if err != nil {
			t.Skip("no NVENC: ", err)
		}
		defer e.close()
		var texs []unsafe.Pointer
		for i := 0; i < nvOutputBuffers+1; i++ {
			desc := texture2DDesc{Width: 1280, Height: 720, Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget | d3d11BindVideoEncoder}
			tex, err := d.texture(desc)
			if err != nil {
				desc.BindFlags = d3d11BindRenderTarget
				if tex, err = d.texture(desc); err != nil {
					t.Fatal(err)
				}
			}
			texs = append(texs, tex)
		}
		var total time.Duration
		const frames = 120
		for i := 0; i < frames; i++ {
			for !e.ready() {
				select {
				case <-e.askedChan():
				case <-time.After(2 * time.Second):
					t.Fatal("the encoder never asked for a frame")
				}
			}
			at := time.Now()
			if err := e.encode(texs[i%len(texs)], time.Duration(i)*time.Second/120, i == 0); err != nil {
				t.Fatalf("frame %d: %v", i, err)
			}
			total += time.Since(at)
		}
		e.drain(2 * time.Second)
		for _, tex := range texs {
			release(tex)
		}
		return total / frames
	}
	asyncAvg := avg(true)
	syncAvg := avg(false)
	t.Logf("encode call: asynchronous %v, synchronous %v", asyncAvg, syncAvg)
	if asyncAvg > 2*time.Millisecond {
		t.Fatalf("an asynchronous submit took %v on average: the loop waits for the encoder", asyncAvg)
	}
}
