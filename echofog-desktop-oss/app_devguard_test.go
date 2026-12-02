package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SEC-REST-1: what protects an unlocked computer that is left or taken.

func guardHome(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)         // os.UserConfigDir on Windows
	t.Setenv("XDG_CONFIG_HOME", dir) // and elsewhere
	t.Setenv("HOME", dir)
}

func TestDeviceGuardDefaults(t *testing.T) {
	guardHome(t)
	g := NewApp().GetDeviceGuard()
	if g.AutoLockMinutes != 10 || !g.LockOnSystemLock || g.HideFromCapture {
		t.Fatalf("defaults %+v, want auto-lock 10 min, lock with the system, capture not hidden", g)
	}
}

// Making the guard weaker (auto-lock off or later, no lock with the system, capture shown again) takes the app
// password: a page in the window cannot switch the protection off by itself. Making it stronger needs nothing.
func TestWeakeningTheGuardTakesThePassword(t *testing.T) {
	guardHome(t)
	a := NewApp()
	stronger := a.GetDeviceGuard()
	stronger.AutoLockMinutes = 5
	stronger.HideFromCapture = true
	var applied []bool
	setCaptureHidden = func(on bool) error { applied = append(applied, on); return nil }
	t.Cleanup(func() { setCaptureHidden = defaultSetCaptureHidden })
	if err := a.SetDeviceGuard(stronger, ""); err != nil {
		t.Fatalf("a stronger guard was refused: %v", err)
	}
	if len(applied) != 1 || !applied[0] {
		t.Fatalf("hiding from capture was not applied to the window: %v", applied)
	}
	for _, weaker := range []DeviceGuard{
		{AutoLockMinutes: 0, LockOnSystemLock: true, HideFromCapture: true},
		{AutoLockMinutes: 60, LockOnSystemLock: true, HideFromCapture: true},
		{AutoLockMinutes: 5, LockOnSystemLock: false, HideFromCapture: true},
		{AutoLockMinutes: 5, LockOnSystemLock: true, HideFromCapture: false},
	} {
		if err := a.SetDeviceGuard(weaker, ""); err == nil {
			t.Fatalf("weakened to %+v without the password", weaker)
		}
	}
	if got := a.GetDeviceGuard(); got != stronger {
		t.Fatalf("a refused change was kept: %+v", got)
	}
	if err := a.SetDeviceGuard(DeviceGuard{AutoLockMinutes: 7, LockOnSystemLock: true}, ""); err == nil {
		t.Fatal("a delay that is not offered was accepted")
	}
}

func TestAutoLockDecides(t *testing.T) {
	g := DeviceGuard{AutoLockMinutes: 10, LockOnSystemLock: true}
	cases := []struct {
		name string
		in   autoLockInput
		want string
	}{
		{"busy", autoLockInput{idle: time.Minute}, ""},
		{"idle", autoLockInput{idle: 10 * time.Minute}, "idle"},
		{"idle in a call", autoLockInput{idle: 30 * time.Minute, inCall: true}, ""},
		{"system locked", autoLockInput{systemLocked: true}, "system"},
		{"system locked in a call", autoLockInput{systemLocked: true, inCall: true}, "system"},
		{"went to sleep", autoLockInput{slept: true}, "sleep"},
		// SEC-REST-1c: a remembered profile opens by itself after a lock, so idle locks nothing but
		// stops its exit; Windows locking and sleep still lock it
		{"idle, remembered", autoLockInput{idle: time.Hour, remembered: true}, ""},
		{"system locked, remembered", autoLockInput{systemLocked: true, remembered: true}, "system"},
		{"went to sleep, remembered", autoLockInput{slept: true, remembered: true}, "sleep"},
		{"idle, not remembered", autoLockInput{idle: time.Hour}, "idle"},
	}
	for _, c := range cases {
		if got := autoLockReason(g, c.in); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if r := autoLockReason(DeviceGuard{}, autoLockInput{idle: time.Hour, systemLocked: true, slept: true}); r != "" {
		t.Errorf("a switched-off guard locked: %q", r)
	}
	if r := autoLockReason(DeviceGuard{AutoLockMinutes: 10}, autoLockInput{systemLocked: true, slept: true}); r != "" {
		t.Errorf("locked with Windows although that is off: %q", r)
	}
}

// Locking with nothing open does nothing and tells nobody.
func TestAutoLockWithoutASessionIsANoOp(t *testing.T) {
	a := NewApp()
	a.ctx = context.Background()
	if a.autoLock("idle") {
		t.Fatal("locked a session that was not open")
	}
}

func TestPasswordAttemptsSlowDownAfterFive(t *testing.T) {
	now := time.Date(2026, 11, 21, 3, 0, 0, 0, time.UTC)
	p := &pwThrottle{now: func() time.Time { return now }}
	for i := 0; i < 5; i++ {
		if w := p.wait(); w != 0 {
			t.Fatalf("attempt %d waits %v", i+1, w)
		}
		p.failed()
	}
	w := p.wait()
	if w <= 0 {
		t.Fatal("no delay after five wrong passwords")
	}
	p.failed()
	if w2 := p.wait(); w2 <= w {
		t.Fatalf("the delay does not grow: %v then %v", w, w2)
	}
	for i := 0; i < 40; i++ {
		p.failed()
	}
	if w := p.wait(); w > pwMaxDelay {
		t.Fatalf("delay %v above the ceiling", w)
	}
	now = now.Add(pwMaxDelay + time.Second)
	if w := p.wait(); w != 0 {
		t.Fatalf("still waiting after the delay: %v", w)
	}
	p.ok()
	p.failed()
	if w := p.wait(); w != 0 {
		t.Fatal("the right password did not reset the count")
	}
}

func TestLoginRefusedWhileWaiting(t *testing.T) {
	a := NewApp()
	a.ctx = context.Background()
	a.SelectProfile("p")
	now := time.Now()
	a.pw.now = func() time.Time { return now }
	for i := 0; i < 6; i++ {
		a.pw.failed()
	}
	err := a.Login("anything")
	if err == nil || !strings.Contains(err.Error(), "too many wrong passwords") {
		t.Fatalf("login while waiting: %v", err)
	}
	if a.getAPI() != nil {
		t.Fatal("a node was opened while waiting")
	}
}

// The web view keeps its data in a folder of the app, the same for every build name; what the old folder held of
// the page's storage moves over once.
func TestWebviewFolderMovesThePageStorageOnce(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "EchoFog-v2-test.exe")
	ls := filepath.Join(old, "EBWebView", "Default", "Local Storage", "leveldb")
	if err := os.MkdirAll(ls, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ls, "000003.log"), []byte("prefs"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(old, "EBWebView", "Default", "Cache")
	_ = os.MkdirAll(cache, 0o700)
	_ = os.WriteFile(filepath.Join(cache, "big"), []byte("cache"), 0o600)

	dst := filepath.Join(root, "EchoFog", "webview")
	moveWebviewStorage(old, dst)
	got, err := os.ReadFile(filepath.Join(dst, "EBWebView", "Default", "Local Storage", "leveldb", "000003.log"))
	if err != nil || string(got) != "prefs" {
		t.Fatalf("the page storage did not move: %v %q", err, got)
	}
	if _, err := os.Stat(filepath.Join(dst, "EBWebView", "Default", "Cache")); !os.IsNotExist(err) {
		t.Error("the cache was copied too")
	}
	if _, err := os.Stat(filepath.Join(old, "EBWebView", "Default", "Local Storage")); !os.IsNotExist(err) {
		t.Error("the old copy of the page storage stayed")
	}
	// a second start finds the new folder and copies nothing over it
	_ = os.MkdirAll(ls, 0o700)
	_ = os.WriteFile(filepath.Join(ls, "000003.log"), []byte("stale"), 0o600)
	moveWebviewStorage(old, dst)
	got, _ = os.ReadFile(filepath.Join(dst, "EBWebView", "Default", "Local Storage", "leveldb", "000003.log"))
	if string(got) != "prefs" {
		t.Fatalf("the second start overwrote the storage: %q", got)
	}
}

// crash.log is written by the Go runtime as it dies: what it says is scrubbed like the log before it is kept or shown.
func TestCrashLogIsScrubbed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crash.log")
	group := strings.Repeat("ab", 32)
	text := "panic: dial 203.0.113.9:443: refused for " + group + "\n\ngoroutine 1 [running]:\nmain.main()\n\tC:/x/main.go:1 +0x1\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	scrubCrashLog(path)
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "203.0.113.9") || strings.Contains(string(b), group) {
		t.Fatalf("crash.log keeps an address or an ID:\n%s", b)
	}
	r := crashReport(text)
	if strings.Contains(r.Text, "203.0.113.9") || strings.Contains(r.Reason, "203.0.113.9") || strings.Contains(r.Text, group) {
		t.Fatalf("the crash report keeps an address or an ID: %+v", r)
	}
}

// The auto-lock wipes the long-term keys and the app stays open: the same profile opens again with its password, in the same
// process. Wrong passwords on the way are counted.
func TestLoginAgainAfterAutoLock(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	a := NewApp()
	a.ctx = context.Background()
	a.SelectProfile("lockme")
	if _, err := a.Register("pass123", ""); err != nil {
		t.Fatal(err)
	}
	if err := a.StartNode(); err != nil {
		t.Fatal(err)
	}
	id := a.GetMyID()
	nodeAPI := a.getAPI()
	if !nodeAPI.KeysInMemory() {
		t.Fatal("the long-term keys are not in memory after the login")
	}
	if !a.autoLock("idle") {
		t.Fatal("an open session was not locked")
	}
	if a.getAPI() != nil {
		t.Fatal("the session is still open after the auto-lock")
	}
	// SEC-REST-1b: the lock wipes the long-term keys, not only closes the session
	if nodeAPI.KeysInMemory() {
		t.Fatal("the auto-lock left the long-term keys in memory")
	}
	for i := 0; i < pwFreeTries; i++ {
		if err := a.Login("wrong"); err == nil {
			t.Fatal("a wrong password opened the profile")
		}
	}
	if a.pw.wait() <= 0 {
		t.Fatal("five wrong passwords at login were not counted")
	}
	a.pw.ok() // the test does not wait the delay out
	if err := a.Login("pass123"); err != nil {
		t.Fatalf("login after the auto-lock: %v", err)
	}
	if err := a.StartNode(); err != nil {
		t.Fatalf("start after the auto-lock: %v", err)
	}
	defer a.Logout()
	if got := a.GetMyID(); got == "" || got != id {
		t.Fatalf("the profile came back as %q, want %q", got, id)
	}
}
