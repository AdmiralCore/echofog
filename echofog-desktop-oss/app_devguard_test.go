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
	t0 := time.Date(2026, 11, 21, 3, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		idle     time.Duration
		locked   bool
		inCall   bool
		prevTick time.Time
		now      time.Time
		want     string
	}{
		{"busy", time.Minute, false, false, t0, t0.Add(5 * time.Second), ""},
		{"idle", 10 * time.Minute, false, false, t0, t0.Add(5 * time.Second), "idle"},
		{"idle in a call", 30 * time.Minute, false, true, t0, t0.Add(5 * time.Second), ""},
		{"system locked", 0, true, false, t0, t0.Add(5 * time.Second), "system"},
		{"system locked in a call", 0, true, true, t0, t0.Add(5 * time.Second), "system"},
		{"woke from sleep", 0, false, false, t0, t0.Add(10 * time.Minute), "sleep"},
		{"first tick", 0, false, false, time.Time{}, t0, ""},
	}
	for _, c := range cases {
		got := autoLockReason(g, autoLockInput{idle: c.idle, systemLocked: c.locked, inCall: c.inCall, prev: c.prevTick, now: c.now})
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	off := DeviceGuard{}
	if r := autoLockReason(off, autoLockInput{idle: time.Hour, systemLocked: true, prev: t0, now: t0.Add(time.Hour)}); r != "" {
		t.Errorf("a switched-off guard locked: %q", r)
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
