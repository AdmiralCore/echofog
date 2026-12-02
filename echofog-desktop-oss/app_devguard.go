package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/pkg/logging"
)

// SEC-REST-1. What protects an unlocked computer that is left or taken: the app locks itself after a while without
// input, when Windows locks or the computer wakes from sleep; a lock stops the node, wipes the long-term keys and
// brings the password screen back. Unlike the emergency lock it does not close the app, so what only the end of the
// process takes (session keys of chats, messages already decrypted) stays in memory. Wrong passwords slow down after five
// tries: that only slows guessing in the window; a copied disk is guarded by the password's key derivation alone.
// The window can be hidden from screen capture where Windows supports it. The settings are kept for this computer
// (not in the profile: the lock must work while no profile is open), next to features.json.

// DeviceGuard is what the Settings card shows and changes.
type DeviceGuard struct {
	AutoLockMinutes  int  `json:"autoLockMinutes"`  // 0: off; otherwise one of autoLockChoices
	LockOnSystemLock bool `json:"lockOnSystemLock"` // lock when Windows locks and after sleep
	HideFromCapture  bool `json:"hideFromCapture"`  // the window is left out of screenshots and screen capture
}

// autoLockChoices are the delays offered, in minutes.
var autoLockChoices = []int{1, 5, 10, 15, 30, 60}

func defaultDeviceGuard() DeviceGuard {
	return DeviceGuard{AutoLockMinutes: 10, LockOnSystemLock: true}
}

var (
	guardMu sync.Mutex
	// setCaptureHidden puts the window in or out of screen capture; a test stands in for it.
	setCaptureHidden        = defaultSetCaptureHidden
	errGuardPassword        = errors.New("enter the app password to weaken the protection")
	errGuardChoice          = errors.New("this auto-lock delay is not offered")
	errTooManyWrongPassword = "too many wrong passwords: try again in %d s"
)

func guardFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "EchoFog", "device-guard.json")
}

func readDeviceGuard() DeviceGuard {
	g := defaultDeviceGuard()
	if b, err := os.ReadFile(guardFile()); err == nil {
		_ = json.Unmarshal(b, &g) // a key the file lacks keeps its default
	}
	if g.AutoLockMinutes != 0 && !offered(g.AutoLockMinutes) {
		g.AutoLockMinutes = defaultDeviceGuard().AutoLockMinutes
	}
	return g
}

func writeDeviceGuard(g DeviceGuard) error {
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	path := guardFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func offered(m int) bool {
	for _, c := range autoLockChoices {
		if c == m {
			return true
		}
	}
	return false
}

// weaker tells whether next protects less than cur in any of its parts.
func weaker(cur, next DeviceGuard) bool {
	lockLater := cur.AutoLockMinutes != 0 && (next.AutoLockMinutes == 0 || next.AutoLockMinutes > cur.AutoLockMinutes)
	return lockLater || (cur.LockOnSystemLock && !next.LockOnSystemLock) || (cur.HideFromCapture && !next.HideFromCapture)
}

// GetDeviceGuard returns the protection of this computer. It works before login.
func (a *App) GetDeviceGuard() DeviceGuard {
	guardMu.Lock()
	defer guardMu.Unlock()
	return readDeviceGuard()
}

// SetDeviceGuard saves the protection. Making it weaker takes the app password of the open profile: a page in the
// window cannot switch it off on its own.
func (a *App) SetDeviceGuard(g DeviceGuard, appPassword string) error {
	if g.AutoLockMinutes != 0 && !offered(g.AutoLockMinutes) {
		return errGuardChoice
	}
	guardMu.Lock()
	cur := readDeviceGuard()
	guardMu.Unlock()
	if weaker(cur, g) {
		if err := a.checkPassword(appPassword); err != nil {
			return err
		}
	}
	// the window first: a setting saved as on while the window still shows would promise what is not so
	if g.HideFromCapture != cur.HideFromCapture {
		if err := setCaptureHidden(g.HideFromCapture); err != nil {
			slog.Warn("Could not change how the window shows in screen capture", "error", err)
			return err
		}
	}
	guardMu.Lock()
	err := writeDeviceGuard(g)
	guardMu.Unlock()
	if err != nil {
		return err
	}
	slog.Info("Device protection changed", "auto_lock_min", g.AutoLockMinutes, "system_lock", g.LockOnSystemLock, "hide_capture", g.HideFromCapture)
	return nil
}

// checkPassword verifies the app password of the open profile, under the same slow-down as the login.
func (a *App) checkPassword(appPassword string) error {
	nodeAPI := a.getAPI()
	if nodeAPI == nil || appPassword == "" {
		return errGuardPassword
	}
	if w := a.pw.wait(); w > 0 {
		return fmt.Errorf(errTooManyWrongPassword, int(w.Round(time.Second)/time.Second))
	}
	if err := nodeAPI.VerifyPassword(appPassword); err != nil {
		a.pw.failed()
		return errors.New("wrong app password")
	}
	a.pw.ok()
	return nil
}

// applyCaptureGuard puts the window out of capture at start when the setting asks it.
func (a *App) applyCaptureGuard() {
	if !a.GetDeviceGuard().HideFromCapture {
		return
	}
	if err := setCaptureHidden(true); err != nil {
		slog.Warn("Could not hide the window from screen capture", "error", err)
	}
}

// ---- auto-lock ----------------------------------------------------------------------------------------------------

const autoLockTick = 5 * time.Second

type autoLockInput struct {
	idle         time.Duration // since the last input on this computer; 0 when unknown
	systemLocked bool
	slept        bool // the computer went to sleep since the last check (the system said so)
	inCall       bool // a call or a stream is open: watching is not leaving
	remembered   bool // this profile opens without its password here ("Remember"): idle does not lock it
}

// autoLockReason says why the app locks now, or "".
func autoLockReason(g DeviceGuard, in autoLockInput) string {
	if g.LockOnSystemLock {
		if in.systemLocked {
			return "system"
		}
		if in.slept {
			return "sleep"
		}
	}
	// A remembered profile opens without its password after a lock, so locking it by idle only stops
	// its exit and relay for nothing; Windows locking and sleep still lock it (SEC-REST-1c).
	if g.AutoLockMinutes > 0 && !in.inCall && !in.remembered && in.idle >= time.Duration(g.AutoLockMinutes)*time.Minute {
		return "idle"
	}
	return ""
}

// runAutoLock checks every few seconds while the app runs.
func (a *App) runAutoLock(ctx context.Context) {
	watchSystemLock()
	t := time.NewTicker(autoLockTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		in := autoLockInput{idle: systemIdle(), systemLocked: systemLocked(), slept: systemSlept()}
		if a.getAPI() == nil {
			continue
		}
		in.inCall = a.inCall()
		in.remembered = a.profileRemembered()
		if r := autoLockReason(a.GetDeviceGuard(), in); r != "" {
			a.autoLock(r)
		}
	}
}

// profileRemembered tells whether the open profile opens without its password on this computer.
func (a *App) profileRemembered() bool {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return false
	}
	remembered, _ := nodeAPI.RememberedUnlock()
	return remembered
}

// inCall tells whether a call or a stream is open on this node.
func (a *App) inCall() (yes bool) {
	defer func() {
		if recover() != nil {
			yes = false
		}
	}()
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return false
	}
	cm := nodeAPI.GetCallManager()
	if cm == nil {
		return false
	}
	_, yes = cm.Snapshot()
	return yes
}

// autoLock stops the node, wipes the long-term keys (identity, wallet, database) and sends the window back to the
// password of the same profile. It does not close the app as the emergency lock does: session keys and decrypted
// messages stay in this process. It reports whether a session was open.
func (a *App) autoLock(reason string) bool {
	if a.getAPI() == nil {
		return false
	}
	a.StopNativeScreen() // before the lock: it asks for the node API
	a.mu.Lock()
	nodeAPI := a.api
	a.api = nil
	ctx := a.ctx
	a.mu.Unlock()
	if nodeAPI == nil {
		return false
	}
	// the node stops first: nothing may still read a key when the keys are wiped
	nodeAPI.StopNode()
	if err := nodeAPI.TriggerPanicButton(); err != nil {
		slog.Warn("Auto-lock: the keys were not all wiped", "error", err)
	}
	a.unlock.closed()
	safeEventsEmit(ctx, "autolock", map[string]any{"reason": reason})
	slog.Info("Locked automatically", "reason", reason)
	return true
}

// ---- password attempts --------------------------------------------------------------------------------------------

const (
	pwFreeTries = 5
	pwMaxDelay  = 5 * time.Minute
)

// pwThrottle slows wrong passwords down: after five, each next try waits 1, 2, 4… seconds, up to five minutes. It
// lives as long as the app runs.
type pwThrottle struct {
	mu    sync.Mutex
	fails int
	until time.Time
	now   func() time.Time
}

func (p *pwThrottle) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// wait is how long the next try has to wait; 0: now.
func (p *pwThrottle) wait() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.until.Sub(p.clock()); d > 0 {
		return d
	}
	return 0
}

func (p *pwThrottle) failed() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fails++
	if p.fails < pwFreeTries {
		return
	}
	shift := p.fails - pwFreeTries
	if shift > 10 {
		shift = 10
	}
	d := time.Second << shift
	if d > pwMaxDelay {
		d = pwMaxDelay
	}
	p.until = p.clock().Add(d)
}

func (p *pwThrottle) ok() {
	p.mu.Lock()
	p.fails, p.until = 0, time.Time{}
	p.mu.Unlock()
}

// loginWait refuses a login while wrong passwords have to wait.
func (a *App) loginWait() error {
	if w := a.pw.wait(); w > 0 {
		secs := int((w + time.Second - 1) / time.Second)
		return fmt.Errorf(errTooManyWrongPassword, secs)
	}
	return nil
}

// loginResult counts a login: a failed one slows the next (the core words a wrong password in more than one way:
// every failure counts), the right one clears the count.
func (a *App) loginResult(err error) {
	if err == nil {
		a.pw.ok()
		return
	}
	a.pw.failed()
}

// ---- the web view's own data --------------------------------------------------------------------------------------

// webviewDataDir is where WebView2 keeps the page's storage, cookies and caches: one folder of the app, whatever
// the program file is called (a test build has another name), so it is known and can be cleaned.
func webviewDataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "EchoFog", "webview")
}

// legacyWebviewDir is the folder WebView2 used before: %APPDATA%\<program file name>.
func legacyWebviewDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, filepath.Base(exe))
}

// pageStorage is the part of a WebView2 folder that holds the page's localStorage.
var pageStorage = filepath.Join("EBWebView", "Default", "Local Storage")

// moveWebviewStorage moves the page's storage from the old folder into the new one, once: a start that finds the
// new folder copies nothing. Caches and cookies stay behind (and go with the old folder).
func moveWebviewStorage(old, dst string) {
	if old == "" || dst == "" || filepath.Clean(old) == filepath.Clean(dst) {
		return
	}
	if _, err := os.Stat(dst); err == nil {
		return
	}
	src := filepath.Join(old, pageStorage)
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		_ = os.MkdirAll(dst, 0o700)
		return
	}
	to := filepath.Join(dst, pageStorage)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		out := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o600)
	})
	if err != nil {
		slog.Warn("Could not move the page storage of the window", "error", err)
		return
	}
	_ = os.RemoveAll(src)
}

// ---- crash.log ----------------------------------------------------------------------------------------------------

// scrubCrashLog rewrites crash.log with addresses masked and long IDs cut: the runtime writes it as it dies, past the
// log's own masking. It reports whether the file changed.
func scrubCrashLog(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 || len(b) > 2*crashLogLimit {
		return false
	}
	clean := logging.Scrub(string(b))
	if clean == string(b) {
		return false
	}
	return os.WriteFile(path, []byte(clean), 0o600) == nil
}

// scrubCrash masks a crash report's text the same way.
func scrubCrash(s string) string { return strings.TrimSpace(logging.Scrub(s)) }
