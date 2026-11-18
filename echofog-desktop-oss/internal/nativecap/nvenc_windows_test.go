//go:build windows

package nativecap

import (
	"sync"
	"testing"
	"time"
	"unsafe"
)

// TestNvEncoderDirect drives the direct NVENC session with blank NV12 frames: the first frame and the
// one asked for are keyframes, every frame comes out once and in order, the temporal layers are told
// apart in the stream, the rate can change on the fly and the session closes. It skips where there is no
// NVIDIA adapter or the driver has no NVENC.
func TestNvEncoderDirect(t *testing.T) {
	if err := Available(); err != nil {
		t.Skip(err)
	}
	d, err := newDevice()
	if err != nil {
		t.Skip(err)
	}
	defer d.close()
	const w, h, fps, frames = 1280, 720, 60, 150
	var mu sync.Mutex
	var got []encodedFrame
	e, err := newNvEncoder(d, w, h, fps, 8000, 3, func(f encodedFrame) {
		mu.Lock()
		got = append(got, f)
		mu.Unlock()
	})
	if err != nil {
		t.Skip("no NVENC: ", err)
	}
	var texs []unsafe.Pointer
	for i := 0; i < nvOutputBuffers+1; i++ {
		desc := texture2DDesc{Width: w, Height: h, Format: dxgiFormatNV12, BindFlags: d3d11BindRenderTarget | d3d11BindVideoEncoder}
		tex, err := d.texture(desc)
		if err != nil {
			desc.BindFlags = d3d11BindRenderTarget
			if tex, err = d.texture(desc); err != nil {
				t.Fatal(err)
			}
		}
		texs = append(texs, tex)
	}
	if e.layerCount() != 3 {
		t.Fatalf("temporal layers asked 3, the session says %d", e.layerCount())
	}
	for i := 0; i < frames; i++ {
		for !e.ready() {
			select {
			case <-e.askedChan():
			case <-time.After(2 * time.Second):
				t.Fatal("the encoder never asked for a frame")
			}
		}
		if i == frames/2 {
			e.setBitrate(4000_000)
			if e.rateBps() != 4000_000 {
				t.Errorf("rate after setBitrate: %d", e.rateBps())
			}
		}
		if err := e.encode(texs[i%len(texs)], time.Duration(i)*time.Second/fps, i == 0 || i == frames/3); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	e.drain(2 * time.Second)
	e.close()
	for _, tex := range texs {
		release(tex)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != frames {
		t.Fatalf("%d frames out of %d", len(got), frames)
	}
	tids := map[uint8]int{}
	var keys []int
	for i, f := range got {
		if want := time.Duration(i) * time.Second / fps; f.pts != want {
			t.Fatalf("frame %d came out with pts %v, want %v (out of order)", i, f.pts, want)
		}
		if f.keyframe {
			keys = append(keys, i)
		}
		if !f.layered {
			t.Fatalf("frame %d: not marked layered", i)
		}
		tids[f.layer.tid]++
	}
	// the keyframe asked for comes within a few frames (the encoder puts it on a base-layer frame)
	if len(keys) != 2 || keys[0] != 0 || keys[1] < frames/3 || keys[1] > frames/3+4 {
		t.Errorf("keyframes at %v, want 0 and one within 4 frames of %d", keys, frames/3)
	}
	if len(tids) < 3 {
		t.Errorf("temporal layers seen %v, want three", tids)
	}
	if err := e.failed(); err != nil {
		t.Errorf("encoder failed: %v", err)
	}
}
