//go:build windows

package nativecap

import (
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// streamPrioEnv is the switch of the stream's priorities (E30-GPU-PRIO-1): "1" asks for them, anything else, or
// nothing, leaves the scheduling as Windows gives it. Only what a process may have without administrator rights is
// asked for; a refusal is told once and the stream runs without it. No setting of the driver or of Windows changes.
const streamPrioEnv = "ECHOFOG_STREAM_PRIO"

func streamPrioWanted() bool { return os.Getenv(streamPrioEnv) == "1" }

const (
	dxgiDevSetGPUThreadPriority = 10 // IDXGIDevice
	dxgiDevGetGPUThreadPriority = 11

	streamGPUThreadPriority = 7 // the top of IDXGIDevice's -7..7

	kmtPriorityHigh = 4 // D3DKMT_SCHEDULINGPRIORITYCLASS_HIGH; realtime, one above, wants a privilege and is not asked for
)

var (
	modgdi32 = windows.NewLazySystemDLL("gdi32.dll")
	modavrt  = windows.NewLazySystemDLL("avrt.dll")

	procSetSchedulingClass = modgdi32.NewProc("D3DKMTSetProcessSchedulingPriorityClass")
	procGetSchedulingClass = modgdi32.NewProc("D3DKMTGetProcessSchedulingPriorityClass")
	procAvSetCharacter     = modavrt.NewProc("AvSetMmThreadCharacteristicsW")
	procAvRevertCharacter  = modavrt.NewProc("AvRevertMmThreadCharacteristics")
)

// prioCalls are the questions put to Windows; the tests put their own in.
type prioCalls struct {
	gpuThread    func(d *device, priority int32) error
	processClass func(class int32) (previous int32, err error)
	mmcss        func(task string) (revert func(), err error)
}

var prioOS = prioCalls{gpuThread: setGPUThreadPriority, processClass: setProcessSchedulingClass, mmcss: joinMMCSS}

func setGPUThreadPriority(d *device, priority int32) error {
	dev, err := queryInterface(d.dev, &iidIDXGIDevice, "IDXGIDevice")
	if err != nil {
		return err
	}
	defer release(dev)
	return comCall(dev, dxgiDevSetGPUThreadPriority, uintptr(priority)).err("SetGPUThreadPriority")
}

// setProcessSchedulingClass sets the GPU scheduling class of this process and says what it was.
func setProcessSchedulingClass(class int32) (int32, error) {
	for _, p := range []*windows.LazyProc{procSetSchedulingClass, procGetSchedulingClass} {
		if err := p.Find(); err != nil {
			return 0, err
		}
	}
	var was int32
	if st, _, _ := procGetSchedulingClass.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&was))); uint32(st) != 0 {
		return 0, fmt.Errorf("D3DKMTGetProcessSchedulingPriorityClass: status %#x", uint32(st))
	}
	if st, _, _ := procSetSchedulingClass.Call(uintptr(windows.CurrentProcess()), uintptr(class)); uint32(st) != 0 {
		return was, fmt.Errorf("D3DKMTSetProcessSchedulingPriorityClass: status %#x", uint32(st))
	}
	return was, nil
}

// joinMMCSS registers the current thread with the multimedia class scheduler under the task.
func joinMMCSS(task string) (func(), error) {
	for _, p := range []*windows.LazyProc{procAvSetCharacter, procAvRevertCharacter} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	name, err := windows.UTF16PtrFromString(task)
	if err != nil {
		return nil, err
	}
	var index uint32
	h, _, callErr := procAvSetCharacter.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&index)))
	if h == 0 {
		return nil, fmt.Errorf("AvSetMmThreadCharacteristics: %w", callErr)
	}
	return func() { procAvRevertCharacter.Call(h) }, nil
}

// The scheduling class belongs to the process: the first stream raises it, the last one to end puts back what was.
var prioClass struct {
	sync.Mutex
	streams int
	was     int32
}

var prioRefused sync.Map // the kinds of refusal already told

func tellRefusal(what string, err error) {
	if _, told := prioRefused.LoadOrStore(what, true); !told {
		slog.Warn("nativecap: stream priority refused, the stream runs without it", "what", what, "error", err)
	}
}

// raiseStreamGPU asks for a higher GPU scheduling priority for the stream's device and the process, and returns what
// takes it back. The device's own priority ends with the device.
func raiseStreamGPU(d *device) (restore func()) {
	if !streamPrioWanted() {
		return func() {}
	}
	prioClass.Lock()
	raised := prioClass.streams > 0
	if !raised {
		was, err := prioOS.processClass(kmtPriorityHigh)
		if err != nil {
			tellRefusal("the process's GPU scheduling class", err)
		} else {
			prioClass.was, raised = was, true
		}
	}
	if raised {
		prioClass.streams++
	}
	prioClass.Unlock()
	gpu := true
	if err := prioOS.gpuThread(d, streamGPUThreadPriority); err != nil {
		tellRefusal("the device's GPU thread priority", err)
		gpu = false
	}
	slog.Info("nativecap: stream GPU priority", "processClassHigh", raised, "deviceThreadPriority", gpu)
	return func() {
		if !raised {
			return
		}
		prioClass.Lock()
		defer prioClass.Unlock()
		if prioClass.streams--; prioClass.streams == 0 {
			if _, err := prioOS.processClass(prioClass.was); err != nil {
				tellRefusal("putting the GPU scheduling class back", err)
			}
		}
	}
}

// streamThread asks the multimedia class scheduler to treat the calling goroutine's thread as one of the task, and
// returns what takes it back; the goroutine stays on its thread between the two.
func streamThread(task string) (restore func()) {
	if !streamPrioWanted() {
		return func() {}
	}
	runtime.LockOSThread()
	revert, err := prioOS.mmcss(task)
	if err != nil {
		tellRefusal("the "+task+" thread class", err)
		runtime.UnlockOSThread()
		return func() {}
	}
	return func() {
		revert()
		runtime.UnlockOSThread()
	}
}
