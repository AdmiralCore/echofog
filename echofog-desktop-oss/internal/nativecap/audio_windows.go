//go:build windows

package nativecap

import (
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The sound of a shared screen. For a window it is what that window's program plays, with the
// processes it started (a browser plays from a child process), so a notification or music from
// another window stays out, as other apps share a window's sound. For a monitor it is everything
// the computer plays except this app's process tree, so viewers hear the game or the film but not
// the call, which the webview (a child of this process) plays. WASAPI process loopback (Windows 10
// 2004 and newer) delivers it as PCM; the interface plays it into the screen-sound track, which
// the webview encodes as Opus like a captured tab's.

var (
	modMmdevapi                     = windows.NewLazySystemDLL("mmdevapi.dll")
	procActivateAudioInterfaceAsync = modMmdevapi.NewProc("ActivateAudioInterfaceAsync")

	iidIAudioClient        = guid("1cb9ad4c-dbfa-4c32-b178-c2f568a703b2")
	iidIAudioCaptureClient = guid("c8adbd64-e71e-48a0-a4de-185c395cd317")
	iidActivateHandler     = guid("41d949ab-9862-444a-80f6-c261334da5eb")
)

// vtable slots
const (
	asyncOpGetActivateResult = 3
	clientInitialize         = 3
	clientStart              = 10
	clientStop               = 11
	clientSetEventHandle     = 13
	clientGetService         = 14
	captureGetBuffer         = 3
	captureReleaseBuffer     = 4
	captureGetNextPacketSize = 5
)

// activateHandler is the completion handler ActivateAudioInterfaceAsync calls; it has to be
// agile, so it says it is.
type activateHandler struct {
	vtbl *[4]uintptr
	refs atomic.Int32
	done chan struct{}
}

var activateHandlerVtbl = [4]uintptr{
	syscall.NewCallback(func(this *activateHandler, iid *windows.GUID, out *unsafe.Pointer) uintptr {
		if *iid == iidIUnknown || *iid == iidActivateHandler || *iid == iidIAgileObject {
			this.refs.Add(1)
			*out = unsafe.Pointer(this)
			return 0
		}
		*out = nil
		return uintptr(0x80004002) // E_NOINTERFACE
	}),
	syscall.NewCallback(func(this *activateHandler) uintptr { return uintptr(this.refs.Add(1)) }),
	syscall.NewCallback(func(this *activateHandler) uintptr { return uintptr(this.refs.Add(-1)) }),
	syscall.NewCallback(func(this *activateHandler, op uintptr) uintptr {
		select {
		case this.done <- struct{}{}:
		default:
		}
		return 0
	}),
}

// AudioCapture is the running capture of the computer's sound.
type AudioCapture struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

// StartAudio captures the sound of a source (a Source ID): a window's program, or for a monitor
// what the computer plays without this process tree. onPCM receives interleaved 48 kHz stereo
// 16-bit frames every 10 ms or so, on a goroutine of its own, and must not keep the slice; while
// nothing plays it receives nothing.
func StartAudio(source string, onPCM func([]byte)) (*AudioCapture, error) {
	a := &AudioCapture{stop: make(chan struct{}), done: make(chan struct{})}
	ready := make(chan error, 1)
	go a.run(soundPID(source), onPCM, ready)
	if err := <-ready; err != nil {
		<-a.done
		return nil, err
	}
	return a, nil
}

// Stop ends the capture and waits for it.
func (a *AudioCapture) Stop() {
	a.once.Do(func() { close(a.stop) })
	<-a.done
}

// run is the capture's goroutine: all of the capture's COM lives on its one OS thread, reconnects
// too. It opens the loopback client (a window's process tree, or all but this one), reports to
// ready, and reads it until Stop; when the device goes (the output device changed) it opens the
// capture again (audioLoop).
func (a *AudioCapture) run(pid uint32, onPCM func([]byte), ready chan<- error) {
	defer close(a.done)
	undo, err := mtaThread()
	if err != nil {
		ready <- err
		return
	}
	defer undo()
	first, err := openWASAPILoopback(pid)
	if err != nil {
		ready <- err
		return
	}
	ready <- nil
	l := &audioLoop{
		open:    func() (loopback, error) { return openWASAPILoopback(pid) },
		onPCM:   onPCM,
		stop:    a.stop,
		backoff: audioBackoff,
		log:     slog.Info,
	}
	l.run(first)
}

// audioBackoff is how long a lost capture waits before each attempt to open it again; the last
// one repeats until it opens or Stop.
var audioBackoff = []time.Duration{500 * time.Millisecond, time.Second, 3 * time.Second}

// loopback is an open sound capture.
type loopback interface {
	// read waits up to ms for sound and passes what the capture holds to onPCM. An error means the
	// capture is broken (its device went) and has to be opened again.
	read(ms uint32, onPCM func([]byte)) error
	close()
}

// audioLoop reads a capture and replaces it when it breaks. Between the break and the new capture
// it passes silence at the pace of the clock (10 ms at a time), so the screen's sound track keeps
// its length instead of jumping when the sound comes back.
type audioLoop struct {
	open    func() (loopback, error)
	onPCM   func([]byte)
	stop    <-chan struct{}
	backoff []time.Duration
	log     func(msg string, args ...any)
}

// run reads cur until Stop, opening it again whenever it breaks; every capture it had is closed.
func (l *audioLoop) run(cur loopback) {
	for {
		err := l.pump(cur)
		cur.close()
		if err == nil {
			return
		}
		if cur = l.reopen(err); cur == nil {
			return
		}
	}
}

// pump reads cur until Stop (nil) or until it breaks (its error).
func (l *audioLoop) pump(cur loopback) error {
	for {
		select {
		case <-l.stop:
			return nil
		default:
		}
		if err := cur.read(100, l.onPCM); err != nil {
			return err
		}
	}
}

// reopen opens the capture again after cause broke it, waiting backoff before each attempt and
// passing silence meanwhile; nil when Stop came first. One log line tells the reconnect.
func (l *audioLoop) reopen(cause error) loopback {
	const step = AudioRate / 100 // 10 ms of frames
	zeros := make([]byte, step*audioBytesPerFrame)
	start := time.Now()
	var sent int64
	silence := func() {
		due := int64(time.Since(start)) * AudioRate / int64(time.Second)
		for ; sent+step <= due; sent += step {
			l.onPCM(zeros)
		}
	}
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	var last error
	for attempt := 0; ; attempt++ {
		wait := time.NewTimer(l.backoff[min(attempt, len(l.backoff)-1)])
	waiting:
		for {
			select {
			case <-l.stop:
				wait.Stop()
				return nil
			case <-tick.C:
				silence()
			case <-wait.C:
				break waiting
			}
		}
		next, err := l.open()
		if err != nil {
			last = err
			continue
		}
		silence()
		l.log("screen sound reconnected after its device changed", "cause", cause, "attempts", attempt+1,
			"gap", time.Since(start).Round(time.Millisecond), "lastErr", last)
		return next
	}
}

// AUDCLNT_E_* codes a capture meets when its device goes. Any failed read breaks the capture;
// these only name why.
const (
	audclntDeviceInvalidated    hresult = -2004287484 // 0x88890004
	audclntServiceNotRunning    hresult = -2004287472 // 0x88890010
	audclntResourcesInvalidated hresult = -2004287450 // 0x88890026
)

// audioError is a failed read of the capture.
type audioError struct {
	op string
	hr hresult
}

// Error says what failed and the HRESULT, by name where it is an AUDCLNT one.
func (e *audioError) Error() string {
	switch e.hr {
	case audclntDeviceInvalidated:
		return e.op + ": AUDCLNT_E_DEVICE_INVALIDATED"
	case audclntServiceNotRunning:
		return e.op + ": AUDCLNT_E_SERVICE_NOT_RUNNING"
	case audclntResourcesInvalidated:
		return e.op + ": AUDCLNT_E_RESOURCES_INVALIDATED"
	}
	return e.op + ": " + hrName(e.hr)
}

// wasapiLoopback is an open, started process loopback capture.
type wasapiLoopback struct {
	client, capture unsafe.Pointer
	event           windows.Handle
	started         bool
	buf             []byte
}

// openWASAPILoopback opens and starts the process loopback of pid's tree (0: all but ours) as
// 48 kHz stereo 16-bit with a buffer event; on a failure it frees what it made.
func openWASAPILoopback(pid uint32) (loopback, error) {
	client, err := activateLoopback(pid)
	if err != nil {
		return nil, err
	}
	l := &wasapiLoopback{client: client}
	if err := l.init(); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

func (l *wasapiLoopback) init() error {
	format := struct {
		Tag, Channels     uint16
		Rate, BytesPerSec uint32
		BlockAlign, Bits  uint16
		Extra             uint16
	}{1 /* PCM */, 2, AudioRate, AudioRate * audioBytesPerFrame, audioBytesPerFrame, 16, 0}
	const flags = 0x00020000 | 0x00040000 | 0x80000000 | 0x08000000 // LOOPBACK | EVENTCALLBACK | AUTOCONVERTPCM | SRC_DEFAULT_QUALITY
	if err := comCall(l.client, clientInitialize, 0 /* shared */, flags, uintptr(200*time.Millisecond/100), 0, uintptr(unsafe.Pointer(&format)), 0).err("IAudioClient.Initialize"); err != nil {
		return err
	}
	event, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return err
	}
	l.event = event
	if err := comCall(l.client, clientSetEventHandle, uintptr(event)).err("SetEventHandle"); err != nil {
		return err
	}
	if err := comCall(l.client, clientGetService, uintptr(unsafe.Pointer(&iidIAudioCaptureClient)), uintptr(unsafe.Pointer(&l.capture))).err("GetService(IAudioCaptureClient)"); err != nil {
		return err
	}
	if err := comCall(l.client, clientStart).err("IAudioClient.Start"); err != nil {
		return err
	}
	l.started = true
	return nil
}

// read waits for the buffer event (or ms) and passes every packet the capture holds. It asks for
// the next packet's size after a timeout too: a capture whose device went gets no more events, and
// only the HRESULT of that call tells it from a quiet one, which has no packets either. A silent
// packet is passed as zeros so the sound keeps its timing.
func (l *wasapiLoopback) read(ms uint32, onPCM func([]byte)) error {
	_, _ = windows.WaitForSingleObject(l.event, ms)
	for {
		var frames uint32
		if hr := comCall(l.capture, captureGetNextPacketSize, uintptr(unsafe.Pointer(&frames))); hr < 0 {
			return &audioError{"GetNextPacketSize", hr}
		}
		if frames == 0 {
			return nil
		}
		var data unsafe.Pointer
		var bufFlags uint32
		// The two zeros are where the device position and its QPC time would go: the sound's
		// timestamp is dropped here (AUDIO-3b).
		if hr := comCall(l.capture, captureGetBuffer, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&bufFlags)), 0, 0); hr < 0 {
			return &audioError{"GetBuffer", hr}
		}
		n := int(frames) * audioBytesPerFrame
		if cap(l.buf) < n {
			l.buf = make([]byte, n)
		}
		buf := l.buf[:n]
		if bufFlags&0x2 == 0 && data != nil { // not AUDCLNT_BUFFERFLAGS_SILENT
			copy(buf, unsafe.Slice((*byte)(data), n))
		} else {
			clear(buf)
		}
		if hr := comCall(l.capture, captureReleaseBuffer, uintptr(frames)); hr < 0 {
			return &audioError{"ReleaseBuffer", hr}
		}
		if n > 0 {
			onPCM(buf)
		}
	}
}

// close stops the client and frees the capture client, the client and the event.
func (l *wasapiLoopback) close() {
	if l.started {
		comCall(l.client, clientStop)
		l.started = false
	}
	release(l.capture)
	release(l.client)
	l.capture, l.client = nil, nil
	if l.event != 0 {
		windows.CloseHandle(l.event)
		l.event = 0
	}
}

// soundPID is the process whose tree a source's sound comes from: a window's program (for a Store
// app, the one inside the frame window, not the frame's host); 0 for a monitor, or a window of
// this app.
func soundPID(source string) uint32 {
	tg, err := target(source)
	if err != nil || tg.hwnd == 0 {
		return 0
	}
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(tg.hwnd, &pid)
	class, _ := windows.UTF16PtrFromString("Windows.UI.Core.CoreWindow")
	if core, _, _ := procFindWindowExW.Call(uintptr(tg.hwnd), 0, uintptr(unsafe.Pointer(class)), 0); core != 0 {
		var inner uint32
		if _, _ = windows.GetWindowThreadProcessId(windows.HWND(core), &inner); inner != 0 {
			pid = inner
		}
	}
	if pid == uint32(os.Getpid()) {
		return 0
	}
	return pid
}

// activateLoopback opens an IAudioClient on the process loopback of pid's process tree, or with
// pid 0 of everything but ours.
func activateLoopback(pid uint32) (unsafe.Pointer, error) {
	if err := procActivateAudioInterfaceAsync.Find(); err != nil {
		return nil, err
	}
	params := struct {
		Type, TargetPID, Mode uint32
	}{1 /* PROCESS_LOOPBACK */, uint32(os.Getpid()), 1 /* EXCLUDE_TARGET_PROCESS_TREE */}
	if pid != 0 {
		params.TargetPID, params.Mode = pid, 0 // INCLUDE_TARGET_PROCESS_TREE
	}
	blob := struct {
		vt   uint16
		_    [3]uint16
		size uint32
		_    uint32
		data unsafe.Pointer
	}{vt: 65 /* VT_BLOB */, size: uint32(unsafe.Sizeof(params)), data: unsafe.Pointer(&params)}
	path, _ := windows.UTF16PtrFromString(`VAD\Process_Loopback`)
	h := &activateHandler{vtbl: &activateHandlerVtbl, done: make(chan struct{}, 1)}
	handlers.Store(h, struct{}{})
	defer time.AfterFunc(5*time.Second, func() { handlers.Delete(h) })
	var op unsafe.Pointer
	if err := procCall(procActivateAudioInterfaceAsync, uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&iidIAudioClient)),
		uintptr(unsafe.Pointer(&blob)), uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&op))).err("ActivateAudioInterfaceAsync"); err != nil {
		return nil, err
	}
	defer release(op)
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
		return nil, errors.New("the system did not open the sound capture")
	}
	var hr hresult
	var client unsafe.Pointer
	if err := comCall(op, asyncOpGetActivateResult, uintptr(unsafe.Pointer(&hr)), uintptr(unsafe.Pointer(&client))).err("GetActivateResult"); err != nil {
		return nil, err
	}
	if err := hr.err("process loopback"); err != nil {
		release(client)
		return nil, err
	}
	return client, nil
}
