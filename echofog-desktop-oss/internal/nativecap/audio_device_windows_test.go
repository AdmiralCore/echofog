//go:build windows

package nativecap

import (
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Switching the default output device from a test: IMMDeviceEnumerator finds the devices,
// IPolicyConfig (undocumented, the one the sound settings use) makes one the default.

var (
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")

	clsidMMDeviceEnumerator = guid("bcde0395-e52f-467c-8e3d-c4579291692e")
	iidIMMDeviceEnumerator  = guid("a95664d2-9614-4f35-a746-de8db63617e6")
	clsidPolicyConfig       = guid("870af99c-171d-4f9e-af0d-e63df40c2bc9")
	iidIPolicyConfig        = guid("f8679f50-850a-41cf-9c72-430f290290c8")
)

const (
	enumEnumAudioEndpoints       = 3
	enumGetDefaultAudioEndpoint  = 4
	collectionGetCount           = 3
	collectionItem               = 4
	deviceGetID                  = 5
	policySetDefaultEndpoint     = 13
	policySetEndpointVisibility  = 14
	eRender, eConsole, stateLive = 0, 0, 1
)

func coCreate(clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	if err := procCall(procCoCreateInstance, uintptr(unsafe.Pointer(clsid)), 0, 0x17 /* CLSCTX_ALL */, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))).err("CoCreateInstance"); err != nil {
		return nil, err
	}
	return out, nil
}

func deviceID(dev unsafe.Pointer) string {
	var p *uint16
	if comCall(dev, deviceGetID, uintptr(unsafe.Pointer(&p))) < 0 || p == nil {
		return ""
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p)
}

// outputDevices is the default output device and the other live ones.
func outputDevices(t *testing.T) (def string, others []string) {
	t.Helper()
	enum, err := coCreate(&clsidMMDeviceEnumerator, &iidIMMDeviceEnumerator)
	if err != nil {
		t.Fatal(err)
	}
	defer release(enum)
	var dev unsafe.Pointer
	if err := comCall(enum, enumGetDefaultAudioEndpoint, eRender, eConsole, uintptr(unsafe.Pointer(&dev))).err("GetDefaultAudioEndpoint"); err != nil {
		t.Fatal(err)
	}
	def = deviceID(dev)
	release(dev)
	var coll unsafe.Pointer
	if err := comCall(enum, enumEnumAudioEndpoints, eRender, stateLive, uintptr(unsafe.Pointer(&coll))).err("EnumAudioEndpoints"); err != nil {
		t.Fatal(err)
	}
	defer release(coll)
	var n uint32
	comCall(coll, collectionGetCount, uintptr(unsafe.Pointer(&n)))
	for i := uint32(0); i < n; i++ {
		var d unsafe.Pointer
		if comCall(coll, collectionItem, uintptr(i), uintptr(unsafe.Pointer(&d))) < 0 {
			continue
		}
		if id := deviceID(d); id != "" && id != def {
			others = append(others, id)
		}
		release(d)
	}
	return def, others
}

// setDefaultOutput makes id the default output device for every role.
func setDefaultOutput(t *testing.T, id string) {
	t.Helper()
	pc, err := coCreate(&clsidPolicyConfig, &iidIPolicyConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer release(pc)
	u, _ := windows.UTF16PtrFromString(id)
	for role := uintptr(0); role < 3; role++ {
		if err := comCall(pc, policySetDefaultEndpoint, uintptr(unsafe.Pointer(u)), role).err("SetDefaultEndpoint"); err != nil {
			t.Fatal(err)
		}
	}
}

// setOutputEnabled turns an output device on or off, as unplugging it would (Sound settings, Disable).
func setOutputEnabled(t *testing.T, id string, on bool) {
	t.Helper()
	pc, err := coCreate(&clsidPolicyConfig, &iidIPolicyConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer release(pc)
	u, _ := windows.UTF16PtrFromString(id)
	v := uintptr(0)
	if on {
		v = 1
	}
	if err := comCall(pc, policySetEndpointVisibility, uintptr(unsafe.Pointer(u)), v).err("SetEndpointVisibility"); err != nil {
		t.Fatal(err)
	}
}

// processCounts is this process's open handles and threads.
func processCounts() (handles, threads uint32) {
	procGetProcessHandleCount := modKernel.NewProc("GetProcessHandleCount")
	procGetProcessHandleCount.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&handles)))
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return handles, 0
	}
	defer windows.CloseHandle(snap)
	var e windows.ThreadEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	pid := uint32(os.Getpid())
	for err := windows.Thread32First(snap, &e); err == nil; err = windows.Thread32Next(snap, &e) {
		if e.OwnerProcessID == pid {
			threads++
		}
	}
	return handles, threads
}

// TestAudioDeviceSwitchBench shares a window's sound (ffplay playing 440 Hz, quietly) and changes
// the output under it: the default device moves to another live one and back; then the sound goes to
// that other device and it is turned off, as unplugged headphones are, and on again. After each step
// the tone has to come back in the shared sound within 3 s, without restarting the capture. The
// device is turned on and the default put back at the end. A fresh capture checks that the player
// itself kept playing after a step; if it did not, the result says nothing and the test skips.
// Handles and threads, counted after the first round (the sound system's own start) and at the
// end, show what the reconnects leak. With _MONITOR=1 it shares a monitor's sound instead (all but
// the capturing process's tree): the player runs from this process, the capture from a copy of the
// test it starts.
//
//	ECHOFOG_AUDIO_BENCH=path\to\ffplay.exe go test -run TestAudioDeviceSwitchBench -v ./internal/nativecap/
func TestAudioDeviceSwitchBench(t *testing.T) {
	ffplay := os.Getenv("ECHOFOG_AUDIO_BENCH")
	if ffplay == "" {
		t.Skip("set ECHOFOG_AUDIO_BENCH to ffplay.exe")
	}
	child := os.Getenv("ECHOFOG_AUDIO_BENCH_CHILD") != ""
	if os.Getenv("ECHOFOG_AUDIO_BENCH_MONITOR") != "" && !child {
		c := exec.Command(ffplay, "-nodisp", "-autoexit", "-loglevel", "quiet", "-f", "lavfi", "-i", "sine=frequency=440:duration=40", "-af", "volume=0.003")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
		time.Sleep(time.Second)
		run := exec.Command(os.Args[0], "-test.run=^TestAudioDeviceSwitchBench$", "-test.v", "-test.count=1")
		run.Env = append(os.Environ(), "ECHOFOG_AUDIO_BENCH_CHILD=1")
		out, err := run.CombinedOutput()
		t.Logf("monitor capture:\n%s", out)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "--- SKIP") {
			t.Skip("the monitor capture skipped")
		}
		return
	}
	undo, err := mtaThread()
	if err != nil {
		t.Fatal(err)
	}
	defer undo()
	def, others := outputDevices(t)
	if def == "" || len(others) == 0 {
		t.Skip("one output device only: switch headphones and speakers by hand (owner's checklist)")
	}
	victim := others[0]
	// on this goroutine's COM thread, before undo: put the default device back, the victim on
	defer setDefaultOutput(t, def)
	defer setOutputEnabled(t, victim, true)

	source := "monitor:0"
	if !child {
		c := exec.Command(ffplay, "-autoexit", "-loglevel", "quiet", "-f", "lavfi", "-i", "sine=frequency=440:duration=40",
			"-af", "volume=0.003", "-showmode", "1", "-x", "320", "-y", "180")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
		var hwnd windows.HWND
		for i := 0; i < 50 && hwnd == 0; i++ {
			time.Sleep(100 * time.Millisecond)
			for _, h := range topWindows() {
				var pid uint32
				_, _ = windows.GetWindowThreadProcessId(h, &pid)
				if int(pid) == c.Process.Pid && windows.IsWindowVisible(h) {
					hwnd = h
				}
			}
		}
		if hwnd == 0 {
			t.Fatal("ffplay showed no window")
		}
		source = "window:" + strconv.FormatUint(uint64(hwnd), 10)
	}

	// the 440 Hz strength of each 250 ms of captured sound, with when it was captured
	type slot struct {
		at  time.Time
		amp float64
	}
	const slotFrames = AudioRate / 4
	listen := func(onSlot func(slot)) (*AudioCapture, error) {
		var mu sync.Mutex
		var s1, s2 float64
		var n int
		k := 2 * math.Cos(2*math.Pi*440/AudioRate)
		return StartAudio(source, func(pcm []byte) {
			mu.Lock()
			defer mu.Unlock()
			for i := 0; i+3 < len(pcm); i += 4 {
				s1, s2 = float64(int16(binary.LittleEndian.Uint16(pcm[i:])))+k*s1-s2, s1
				if n++; n == slotFrames {
					onSlot(slot{time.Now(), math.Sqrt(s1*s1+s2*s2-k*s1*s2) / slotFrames})
					s1, s2, n = 0, 0, 0
				}
			}
		})
	}
	var mu sync.Mutex
	var slots []slot
	time.Sleep(time.Second) // let ffplay start playing
	a, err := listen(func(s slot) { mu.Lock(); slots = append(slots, s); mu.Unlock() })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	heard := func(from time.Time, within time.Duration) (time.Duration, bool) {
		deadline := time.Now().Add(within + time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			for _, s := range slots {
				if s.at.After(from) && s.amp > 1 {
					mu.Unlock()
					return s.at.Sub(from), true
				}
			}
			mu.Unlock()
			time.Sleep(50 * time.Millisecond)
		}
		return 0, false
	}
	if _, ok := heard(time.Now(), 2*time.Second); !ok {
		t.Fatal("the tone is not heard before any switch")
	}
	var h0, th0 uint32
	steps := []struct {
		name string
		do   func()
	}{
		{"default to another device", func() { setDefaultOutput(t, victim) }},
		{"default back", func() { setDefaultOutput(t, def) }},
		{"default to another device", func() { setDefaultOutput(t, victim) }},
		{"that device off (unplugged)", func() { setOutputEnabled(t, victim, false) }},
		{"that device on again", func() { setOutputEnabled(t, victim, true) }},
		{"default back", func() { setDefaultOutput(t, def) }},
	}
	for i, step := range steps {
		if i == 2 {
			h0, th0 = processCounts()
		}
		step.do()
		switched := time.Now()
		time.Sleep(300 * time.Millisecond) // the change itself mutes for a moment
		back, ok := heard(switched.Add(300*time.Millisecond), 3*time.Second)
		if !ok {
			// did the player go on playing? a fresh capture tells
			var fresh atomic.Bool
			b, err := listen(func(s slot) {
				if s.amp > 1 {
					fresh.Store(true)
				}
			})
			if err == nil {
				time.Sleep(time.Second)
				b.Stop()
			}
			if !fresh.Load() {
				t.Skipf("step %d (%s): the player stopped playing; nothing to measure", i+1, step.name)
			}
			t.Fatalf("step %d (%s): the tone did not come back within 3 s (a fresh capture hears it)", i+1, step.name)
		}
		t.Logf("step %d (%s): tone back %v after it", i+1, step.name, back.Round(10*time.Millisecond)+300*time.Millisecond)
	}
	h1, th1 := processCounts()
	t.Logf("from step 3 to the end: handles %d -> %d, threads %d -> %d", h0, h1, th0, th1)
	if h1 > h0+20 {
		t.Errorf("handles grew by %d over four changes", h1-h0)
	}
	if th1 > th0+4 {
		t.Errorf("threads grew by %d over four changes", th1-th0)
	}
}
