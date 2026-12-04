//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The card's own account of itself, through NVIDIA's management library (nvml.dll, installed with the driver).
// Only queries are called: nothing about the card is changed.
var (
	nvmlDLL         = windows.NewLazySystemDLL("nvml.dll")
	nvmlInit        = nvmlDLL.NewProc("nvmlInit_v2")
	nvmlByIndex     = nvmlDLL.NewProc("nvmlDeviceGetHandleByIndex_v2")
	nvmlPState      = nvmlDLL.NewProc("nvmlDeviceGetPerformanceState")
	nvmlClockInfo   = nvmlDLL.NewProc("nvmlDeviceGetClockInfo")
	nvmlEncoderUtil = nvmlDLL.NewProc("nvmlDeviceGetEncoderUtilization")

	nvmlOnce   sync.Once
	nvmlDevice uintptr // the first card; a machine with several NVIDIA cards reports that one
	nvmlErr    error
)

// nvmlClockType_t
const (
	nvmlClockGraphics = 0
	nvmlClockMem      = 2
	nvmlClockVideo    = 3
)

// nvmlCall calls a query of the library. The arguments are often addresses of the caller's variables: the directive
// moves them to the heap, so that a growing stack cannot leave the library writing to where they were.
//
//go:uintptrescapes
func nvmlCall(p *windows.LazyProc, args ...uintptr) error {
	if err := p.Find(); err != nil {
		return err
	}
	if st, _, _ := p.Call(args...); st != 0 {
		return fmt.Errorf("%s: status %d", p.Name, st)
	}
	return nil
}

func openNVML() error {
	nvmlOnce.Do(func() {
		if err := nvmlDLL.Load(); err != nil {
			nvmlErr = errors.New("no nvml.dll: " + err.Error())
			return
		}
		if nvmlErr = nvmlCall(nvmlInit); nvmlErr == nil {
			nvmlErr = nvmlCall(nvmlByIndex, 0, uintptr(unsafe.Pointer(&nvmlDevice)))
		}
	})
	return nvmlErr
}

// readGPUState asks the card for its performance state, clocks and encoder load.
func readGPUState() (GPUState, error) {
	if err := openNVML(); err != nil {
		return GPUState{}, err
	}
	var pstate, gr, mem, video, enc, period uint32
	err := errors.Join(
		nvmlCall(nvmlPState, nvmlDevice, uintptr(unsafe.Pointer(&pstate))),
		nvmlCall(nvmlClockInfo, nvmlDevice, nvmlClockGraphics, uintptr(unsafe.Pointer(&gr))),
		nvmlCall(nvmlClockInfo, nvmlDevice, nvmlClockMem, uintptr(unsafe.Pointer(&mem))),
		nvmlCall(nvmlClockInfo, nvmlDevice, nvmlClockVideo, uintptr(unsafe.Pointer(&video))),
		nvmlCall(nvmlEncoderUtil, nvmlDevice, uintptr(unsafe.Pointer(&enc)), uintptr(unsafe.Pointer(&period))),
	)
	if err != nil {
		return GPUState{}, err
	}
	return GPUState{PState: int(pstate), ClockMHz: int(gr), MemMHz: int(mem), VideoMHz: int(video), EncPct: int(enc)}, nil
}

// watchGPU keeps the card's state of the last second in the stream's figures, on its own goroutine so that a slow
// answer holds no frame. A machine where it cannot be read has none.
func (s *Stream) watchGPU(stop <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		g, err := readGPUState()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.st.GPU = &g
		s.mu.Unlock()
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}
