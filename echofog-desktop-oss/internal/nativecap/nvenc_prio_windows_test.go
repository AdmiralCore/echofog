//go:build windows

package nativecap

import (
	"fmt"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var iidIDXGIDevicePriority = guid("54ec77fa-1377-44e6-8c32-88fd5f44c84c") // IDXGIDevice

const (
	dxgiDevSetGPUThreadPriority = 10
	dxgiDevGetGPUThreadPriority = 11

	kmtPriorityHigh = 4 // D3DKMT_SCHEDULINGPRIORITYCLASS_HIGH
)

// raisePriority asks for a higher GPU priority in a way a process may without administrator rights and without
// touching the driver's settings, and says what came of it: dxgi is this device's GPU thread priority, kmt the
// process's scheduling priority class.
func raisePriority(d *device, how string) string {
	switch how {
	case "dxgi":
		dev, err := queryInterface(d.dev, &iidIDXGIDevicePriority, "IDXGIDevice")
		if err != nil {
			return err.Error()
		}
		defer release(dev)
		if err := comCall(dev, dxgiDevSetGPUThreadPriority, 7).err("SetGPUThreadPriority"); err != nil {
			return err.Error()
		}
		var got int32
		if err := comCall(dev, dxgiDevGetGPUThreadPriority, uintptr(unsafe.Pointer(&got))).err("GetGPUThreadPriority"); err != nil {
			return err.Error()
		}
		return fmt.Sprintf("GPU thread priority %d", got)
	case "kmt":
		gdi := windows.NewLazySystemDLL("gdi32.dll")
		set, get := gdi.NewProc("D3DKMTSetProcessSchedulingPriorityClass"), gdi.NewProc("D3DKMTGetProcessSchedulingPriorityClass")
		if err := set.Find(); err != nil {
			return err.Error()
		}
		st, _, _ := set.Call(uintptr(windows.CurrentProcess()), kmtPriorityHigh)
		var got int32
		gst, _, _ := get.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&got)))
		return fmt.Sprintf("set high: status %#x; class now %d (status %#x)", uint32(st), got, uint32(gst))
	}
	return "unknown"
}

// keepBusy encodes the loaded frames as fast as the encoder takes them for the given time, in a session of its own,
// and returns how many went in: what a stand does to have the card busy before it measures.
func keepBusy(d *device, w, h, fps, kbps, layers int, textures []unsafe.Pointer, span time.Duration) (int, error) {
	var out atomic.Int64
	enc, err := newNvEncoderMode(d, w, h, fps, kbps, layers, func(encodedFrame) { out.Add(1) }, nvAsyncWanted())
	if err != nil {
		return 0, err
	}
	defer enc.close()
	n := 0
	for start := time.Now(); time.Since(start) < span; n++ {
		for !enc.ready() {
			select {
			case <-enc.askedChan():
			case <-time.After(2 * time.Second):
				return n, fmt.Errorf("the encoder stopped asking for frames while warming up: %v", enc.failed())
			}
		}
		if err := enc.encode(textures[n%len(textures)], time.Duration(n)*time.Second/time.Duration(fps), n == 0); err != nil {
			return n, err
		}
	}
	enc.drain(2 * time.Second)
	return n, nil
}
