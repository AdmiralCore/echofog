//go:build windows

package nativecap

import (
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// NVENC asynchronous encoding (CAPTURE-FIX-3b): the encoder takes a frame and returns at once; each output buffer has
// a completion event that is set when its bitstream is ready, so the output side waits for the event, not the
// stream's loop. The offsets follow nvEncodeAPI.h 12.1: the function list in its header order (nvEncRegisterAsyncEvent
// is the 24th pointer after the version, nvEncUnregisterAsyncEvent the 25th) and NV_ENC_EVENT_PARAMS.
const (
	offNvRegisterAsyncEvent   = 192
	offNvUnregisterAsyncEvent = 200
	ver_EVENT                 = 1895890956 // NVENCAPI_STRUCT_VERSION(1)
	size_NV_ENC_EVENT_PARAMS  = 776
	off_EVENT_completionEvent = 8
	nvWaitForever             = 0xFFFFFFFF
)

// nvAsyncWanted says whether the session asks for asynchronous encoding: on by default, ECHOFOG_NV_ASYNC=0 keeps
// the synchronous path (for comparing the two on one machine).
func nvAsyncWanted() bool { return os.Getenv("ECHOFOG_NV_ASYNC") != "0" }

// newNvEncoder opens the direct session asynchronously when it is wanted, and falls back to the synchronous one
// when the driver refuses it, keeping the reason (asyncNote) and writing it to the log.
func newNvEncoder(d *device, width, height, fps, bitrateKbps, layers int, out func(encodedFrame)) (*nvEncoder, error) {
	if nvAsyncWanted() {
		e, err := newNvEncoderMode(d, width, height, fps, bitrateKbps, layers, out, true)
		if err == nil {
			e.asyncNote = "asynchronous"
			slog.Info("NVENC encodes asynchronously", "fps", fps, "buffers", len(e.bufs))
			return e, nil
		}
		note := "asynchronous session refused: " + err.Error()
		slog.Warn("NVENC encodes synchronously", "reason", note)
		e, err = newNvEncoderMode(d, width, height, fps, bitrateKbps, layers, out, false)
		if err != nil {
			return nil, err
		}
		e.asyncNote = note
		return e, nil
	}
	e, err := newNvEncoderMode(d, width, height, fps, bitrateKbps, layers, out, false)
	if err != nil {
		return nil, err
	}
	e.asyncNote = "synchronous (ECHOFOG_NV_ASYNC=0)"
	return e, nil
}

// registerCompletionEvents gives every output buffer its completion event, registered with the session.
func (e *nvEncoder) registerCompletionEvents() error {
	for _, bs := range e.bufs {
		ev, err := windows.CreateEvent(nil, 0, 0, nil)
		if err != nil {
			return fmt.Errorf("completion event: %w", err)
		}
		p := newNvBuf(size_NV_ENC_EVENT_PARAMS, ver_EVENT)
		p.u64(off_EVENT_completionEvent, uint64(ev))
		st := nvCall(e.fn(offNvRegisterAsyncEvent), uintptr(e.enc), p.addr())
		runtime.KeepAlive(p)
		if st != 0 {
			windows.CloseHandle(ev)
			return e.nvErr("RegisterAsyncEvent", st)
		}
		e.events[bs] = ev
	}
	return nil
}

// unregisterCompletionEvents takes the events back from the session and closes them (before the session is destroyed).
func (e *nvEncoder) unregisterCompletionEvents() {
	for bs, ev := range e.events {
		p := newNvBuf(size_NV_ENC_EVENT_PARAMS, ver_EVENT)
		p.u64(off_EVENT_completionEvent, uint64(ev))
		nvCall(e.fn(offNvUnregisterAsyncEvent), uintptr(e.enc), p.addr())
		runtime.KeepAlive(p)
		windows.CloseHandle(ev)
		delete(e.events, bs)
	}
}

// awaitCompletion waits until the frame in bitstream buffer bs is encoded (asynchronous sessions only).
func (e *nvEncoder) awaitCompletion(bs unsafe.Pointer) {
	if !e.async {
		return
	}
	if ev, ok := e.events[bs]; ok {
		windows.WaitForSingleObject(ev, nvWaitForever)
	}
}
