//go:build windows

package nativecap

import (
	"errors"
	"testing"
	"time"
	"unsafe"
)

// stubEncoder stands in for an encoder in the selection tests.
type stubEncoder struct{ name string }

func (s *stubEncoder) ready() bool                                      { return true }
func (s *stubEncoder) encode(unsafe.Pointer, time.Duration, bool) error { return nil }
func (s *stubEncoder) setBitrate(uint32)                                {}
func (s *stubEncoder) drain(time.Duration)                              {}
func (s *stubEncoder) close()                                           {}
func (s *stubEncoder) failed() error                                    { return nil }
func (s *stubEncoder) askedChan() <-chan struct{}                       { return nil }
func (s *stubEncoder) rateBps() uint64                                  { return 0 }
func (s *stubEncoder) label() string                                    { return s.name }
func (s *stubEncoder) layerCount() int                                  { return 1 }

// stubOpeners replaces the two ways to open an encoder and counts the calls.
func stubOpeners(t *testing.T, nvErr error) (nvCalls, mfCalls *int) {
	t.Helper()
	nvCalls, mfCalls = new(int), new(int)
	oldNv, oldMF := startNvEncoder, startMFEncoder
	t.Cleanup(func() { startNvEncoder, startMFEncoder = oldNv, oldMF })
	startNvEncoder = func(*device, int, int, int, int, int, func(encodedFrame)) (frameEncoder, error) {
		*nvCalls++
		if nvErr != nil {
			return nil, nvErr
		}
		return &stubEncoder{name: "nv"}, nil
	}
	startMFEncoder = func(*device, int, int, int, int, int, func(encodedFrame)) (frameEncoder, error) {
		*mfCalls++
		return &stubEncoder{name: "mf"}, nil
	}
	return nvCalls, mfCalls
}

func TestNewEncoderSelection(t *testing.T) {
	cases := []struct {
		name    string
		vendor  uint32
		env     string
		nvErr   error
		want    string
		nvTried int
		mfTried int
	}{
		{"NVIDIA, NVENC opens", nvidiaVendor, "", nil, "nv", 1, 0},
		{"NVIDIA, NVENC fails: Media Foundation", nvidiaVendor, "", errors.New("no session"), "mf", 1, 1},
		{"NVIDIA, ECHOFOG_ENCODER=mft: Media Foundation, NVENC not tried", nvidiaVendor, "mft", nil, "mf", 0, 1},
		{"another vendor: Media Foundation, NVENC not tried", 0x1002, "", nil, "mf", 0, 1},
		{"Intel: Media Foundation, NVENC not tried", 0x8086, "", nil, "mf", 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ECHOFOG_ENCODER", c.env)
			nv, mf := stubOpeners(t, c.nvErr)
			e, err := newEncoder(&device{adapterVendor: c.vendor}, 1280, 720, 60, 8000, 1, func(encodedFrame) {})
			if err != nil {
				t.Fatal(err)
			}
			if e.label() != c.want {
				t.Errorf("got the %q encoder, want %q", e.label(), c.want)
			}
			if *nv != c.nvTried || *mf != c.mfTried {
				t.Errorf("NVENC opened %d times (want %d), Media Foundation %d (want %d)", *nv, c.nvTried, *mf, c.mfTried)
			}
		})
	}
}

// When both fail, the Media Foundation error comes out.
func TestNewEncoderBothFail(t *testing.T) {
	t.Setenv("ECHOFOG_ENCODER", "")
	stubOpeners(t, errors.New("no session"))
	want := errors.New("no MFT")
	startMFEncoder = func(*device, int, int, int, int, int, func(encodedFrame)) (frameEncoder, error) { return nil, want }
	if _, err := newEncoder(&device{adapterVendor: nvidiaVendor}, 1280, 720, 60, 8000, 1, func(encodedFrame) {}); !errors.Is(err, want) {
		t.Fatalf("error %v, want %v", err, want)
	}
}
