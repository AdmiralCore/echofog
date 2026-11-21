package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// SEC-REST-1b: the places that call the protection of SEC-REST-1, each checked where it is called.

// A start scrubs what the last run's crash left in crash.log: an address or a full ID does not stay on disk.
func TestStartScrubsTheCrashLog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LocalAppData", dir)   // os.UserCacheDir on Windows
	t.Setenv("XDG_CACHE_HOME", dir) // and elsewhere
	t.Setenv("HOME", dir)
	path := crashLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	group := strings.Repeat("cd", 32)
	text := "panic: dial 198.51.100.7:443: refused for " + group + "\n\ngoroutine 1 [running]:\nmain.main()\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) }) // let the folder go
	keepCrashes()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "198.51.100.7") || strings.Contains(string(b), group) {
		t.Fatalf("crash.log keeps an address or an ID after a start:\n%s", b)
	}
}

// The window is hidden from capture as soon as it exists, when the setting asks it.
func TestTheWindowIsHiddenFromCaptureWhenItLoads(t *testing.T) {
	guardHome(t)
	g := defaultDeviceGuard()
	g.HideFromCapture = true
	if err := writeDeviceGuard(g); err != nil {
		t.Fatal(err)
	}
	var applied []bool
	setCaptureHidden = func(on bool) error { applied = append(applied, on); return nil }
	oldJS := execJS
	execJS = func(context.Context, string) {}
	t.Cleanup(func() { setCaptureHidden, execJS = defaultSetCaptureHidden, oldJS })
	NewApp().domReady(context.Background())
	if len(applied) != 1 || !applied[0] {
		t.Fatalf("the window was not hidden from capture when it loaded: %v", applied)
	}
}

// Changing the password, remembering the unlock, showing the TON phrase and deleting a group check the app password inside an open session: wrong ones count
// toward the same delay as the login, and while it runs they are refused before the password is tried.
func TestPasswordChecksInTheSessionShareTheAttemptCount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	a := NewApp()
	a.ctx = context.Background()
	a.SelectProfile("count")
	if _, err := a.Register("pass12345", ""); err != nil {
		t.Fatal(err)
	}
	defer a.Logout()
	now := time.Now()
	a.pw.now = func() time.Time { return now } // the delay does not run out while argon2 works
	for i := 0; i < pwFreeTries; i++ {
		if err := a.ChangePassword("wrong", "newpass123"); err == nil {
			t.Fatal("a wrong password changed the password")
		}
	}
	if a.pw.wait() <= 0 {
		t.Fatal("five wrong passwords at the password change were not counted")
	}
	if err := a.ChangePassword("pass12345", "newpass123"); err == nil || !strings.Contains(err.Error(), "too many wrong passwords") {
		t.Fatalf("a password change while waiting: %v", err)
	}
	if err := a.getAPI().VerifyPassword("pass12345"); err != nil {
		t.Fatalf("the password changed while waiting: %v", err)
	}
	if err := a.RememberUnlock("pass12345", true); err == nil || !strings.Contains(err.Error(), "too many wrong passwords") {
		t.Fatalf("remembering the unlock while waiting: %v", err)
	}
	if err := a.DeleteGroup("00", "pass12345"); err == nil || !strings.Contains(err.Error(), "too many wrong passwords") {
		t.Fatalf("deleting a group while waiting: %v", err)
	}
	if _, err := a.ExportTonRecoveryPhrase("pass12345"); err == nil || !strings.Contains(err.Error(), "too many wrong passwords") {
		t.Fatalf("showing the TON phrase while waiting: %v", err)
	}
	a.pw.ok()
	if _, err := a.ExportTonRecoveryPhrase("wrong"); err == nil {
		t.Fatal("a wrong password showed the TON phrase")
	}
	if err := a.DeleteGroup("00", "wrong"); err == nil {
		t.Fatal("a wrong password deleted a group")
	}
	if a.pw.fails != 2 {
		t.Fatalf("wrong passwords at the TON phrase and the group deletion counted %d, want 2", a.pw.fails)
	}
	a.pw.ok()
	// the right password gets past the check on the open profile (the group itself is unknown here)
	if err := a.DeleteGroup("00", "pass12345"); err == nil || err.Error() == "wrong app password" {
		t.Fatalf("the right password at the group deletion: %v", err)
	}
	if api.RememberSupported() {
		if err := a.RememberUnlock("wrong", true); err == nil {
			t.Fatal("a wrong password remembered the unlock")
		}
		if a.pw.fails != 1 {
			t.Fatalf("a wrong password at remembering the unlock counted %d", a.pw.fails)
		}
	}
	a.pw.failed()
	if err := a.ChangePassword("pass12345", "newpass123"); err != nil {
		t.Fatal(err)
	}
	if a.pw.fails != 0 {
		t.Fatalf("the right password did not clear the count: %d", a.pw.fails)
	}
}

// Deleting a profile that is not open checks its password on disk: wrong ones count as well.
func TestDeletingAnotherProfileCountsWrongPasswords(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, ".echofog", "profiles", "other")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	a := NewApp()
	a.SetProfileService(&defaultProfileService{
		home: func() (string, error) { return tmp, nil },
		verify: func(_, pw string) error {
			if pw == "correct" {
				return nil
			}
			return errors.New("bad password")
		},
	})
	for i := 0; i < pwFreeTries; i++ {
		if err := a.DeleteProfile("other", "nope"); err == nil {
			t.Fatal("a wrong password deleted the profile")
		}
	}
	if a.pw.wait() <= 0 {
		t.Fatal("five wrong passwords at deleting a profile were not counted")
	}
	if err := a.DeleteProfile("other", "correct"); err == nil || !strings.Contains(err.Error(), "too many wrong passwords") {
		t.Fatalf("a deletion while waiting: %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the profile went while waiting: %v", err)
	}
	a.pw.ok()
	if err := a.DeleteProfile("other", "correct"); err != nil {
		t.Fatal(err)
	}
	if a.pw.fails != 0 {
		t.Fatalf("the right password did not clear the count: %d", a.pw.fails)
	}
}
