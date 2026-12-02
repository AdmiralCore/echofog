//go:build windows

package main

import (
	"errors"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows side of the device guard (SEC-REST-1): the time since the last input, the lock of the session (heard
// by a message-only window of its own, so the app's window is not touched) and the capture affinity of the window.

var (
	dgUser32   = windows.NewLazySystemDLL("user32.dll")
	dgKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dgWtsapi32 = windows.NewLazySystemDLL("wtsapi32.dll")

	procGetLastInputInfo          = dgUser32.NewProc("GetLastInputInfo")
	procGetTickCount              = dgKernel32.NewProc("GetTickCount")
	procRegisterClassExW          = dgUser32.NewProc("RegisterClassExW")
	procCreateWindowExW           = dgUser32.NewProc("CreateWindowExW")
	procDefWindowProcW            = dgUser32.NewProc("DefWindowProcW")
	procGetMessageW               = dgUser32.NewProc("GetMessageW")
	procDispatchMessageW          = dgUser32.NewProc("DispatchMessageW")
	procSetWindowDisplayAffinity  = dgUser32.NewProc("SetWindowDisplayAffinity")
	procWTSRegisterSessionNotif   = dgWtsapi32.NewProc("WTSRegisterSessionNotification")
	procRegisterSuspendResume     = dgUser32.NewProc("RegisterSuspendResumeNotification")
	procGetModuleHandleW          = dgKernel32.NewProc("GetModuleHandleW")
	sessionLocked                 atomic.Bool
	slept                         atomic.Bool
	watchLockOnce                 sync.Once
	ownWindowsMu                  sync.Mutex
	ownWindows                    []windows.HWND
	ownWindowsSelf                uint32
	enumOwnWindows                = windows.NewCallback(enumOwnWindow)
	lockWndProc                   = windows.NewCallback(lockWindowProc)
	errNoWindow                   = errors.New("the window of the app was not found")
	errCaptureAffinityUnsupported = errors.New("this Windows cannot hide a window from capture")
)

const (
	wmWTSSessionChange = 0x02B1
	wmPowerBroadcast   = 0x0218
	pbtAPMSuspend      = 0x4
	wtsSessionLock     = 0x7
	wtsSessionUnlock   = 0x8
	wdaNone            = 0x0
	wdaMonitor         = 0x1
	wdaExcludeCapture  = 0x11 // Windows 10 2004 and later
)

type lastInputInfo struct {
	size uint32
	time uint32
}

// systemIdle is how long nobody touched the keyboard or the mouse of this session.
func systemIdle() time.Duration {
	li := lastInputInfo{size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	if r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&li))); r == 0 {
		return 0
	}
	now, _, _ := procGetTickCount.Call()
	return time.Duration(uint32(now)-li.time) * time.Millisecond // the tick count wraps after 49 days: uint32 arithmetic
}

func systemLocked() bool { return sessionLocked.Load() }

// systemSlept reports, once, that the computer went to sleep since the last call.
func systemSlept() bool { return slept.Swap(false) }

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type winMsg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
	private uint32
}

func lockWindowProc(hwnd windows.HWND, msg uint32, wParam, lParam uintptr) uintptr {
	if msg == wmPowerBroadcast && wParam == pbtAPMSuspend {
		slept.Store(true)
		return 1
	}
	if msg == wmWTSSessionChange {
		switch wParam {
		case wtsSessionLock:
			sessionLocked.Store(true)
		case wtsSessionUnlock:
			sessionLocked.Store(false)
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

// watchSystemLock starts, once, a message-only window that hears the session lock and unlock and the going to
// sleep. The session notification fails while Terminal Services is still starting (an autostart right after logon):
// it is tried again for a few minutes, and a failure is logged.
func watchSystemLock() {
	watchLockOnce.Do(func() {
		go func() {
			runtime.LockOSThread() // a window's messages come to the thread that made it
			inst, _, _ := procGetModuleHandleW.Call(0)
			name, _ := windows.UTF16PtrFromString("EchoFogSessionWatch")
			wc := wndClassEx{size: uint32(unsafe.Sizeof(wndClassEx{})), wndProc: lockWndProc, instance: windows.Handle(inst), className: name}
			if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
				slog.Warn("Auto-lock: cannot hear the lock of Windows", "error", err)
				return
			}
			const hwndMessage = ^uintptr(2) // HWND_MESSAGE, (HWND)-3
			h, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(name)), 0, 0, 0, 0, 0, 0, hwndMessage, 0, inst, 0)
			if h == 0 {
				slog.Warn("Auto-lock: cannot hear the lock of Windows", "error", err)
				return
			}
			if r, _, err := procRegisterSuspendResume.Call(h, 0 /* DEVICE_NOTIFY_WINDOW_HANDLE */); r == 0 {
				slog.Warn("Auto-lock: cannot hear the sleep of the computer", "error", err)
			}
			registered := false
			for i := 0; i < 36 && !registered; i++ { // up to three minutes
				if r, _, _ := procWTSRegisterSessionNotif.Call(h, 0 /* NOTIFY_FOR_THIS_SESSION */); r != 0 {
					registered = true
					break
				}
				time.Sleep(5 * time.Second)
			}
			if !registered {
				slog.Warn("Auto-lock: cannot hear the lock of Windows; idle and sleep still lock")
			}
			var m winMsg
			for {
				r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
				if int32(r) <= 0 {
					return
				}
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
		}()
	})
}

func enumOwnWindow(h windows.HWND, _ uintptr) uintptr {
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(h, &pid)
	if pid == ownWindowsSelf {
		ownWindows = append(ownWindows, h)
	}
	return 1
}

// defaultSetCaptureHidden leaves the app's windows out of screenshots and screen capture (WDA_EXCLUDEFROMCAPTURE),
// or, on a Windows too old for that, shows them black in a capture (WDA_MONITOR); off puts them back.
func defaultSetCaptureHidden(on bool) error {
	ownWindowsMu.Lock()
	ownWindows, ownWindowsSelf = nil, uint32(os.Getpid())
	_ = windows.EnumWindows(enumOwnWindows, nil)
	hs := ownWindows
	ownWindows = nil
	ownWindowsMu.Unlock()
	if len(hs) == 0 {
		return errNoWindow
	}
	set := 0
	for _, h := range hs {
		if !on {
			if r, _, _ := procSetWindowDisplayAffinity.Call(uintptr(h), wdaNone); r != 0 {
				set++
			}
			continue
		}
		if r, _, _ := procSetWindowDisplayAffinity.Call(uintptr(h), wdaExcludeCapture); r != 0 {
			set++
			continue
		}
		if r, _, _ := procSetWindowDisplayAffinity.Call(uintptr(h), wdaMonitor); r != 0 {
			set++
		}
	}
	if set == 0 {
		return errCaptureAffinityUnsupported
	}
	return nil
}
