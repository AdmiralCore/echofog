package app

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// Service lines of a chat that only this device shows: they are not written into the conversation log, so neither
// the other side nor another device of this account gets them. A line is a code; the screen has the words.

// The codes of the lines.
const (
	LocalSessionReset = "session-reset" // the encryption with the contact was set up anew
	LocalCodeVerified = "code-verified" // the safety code of the contact was marked as compared
	LocalNewDevice    = "new-device"    // the contact's signed list gained a device
	LocalDeviceOff    = "device-off"    // this device was taken out of the account
)

// NoticeLocalLine: a chat got a service line of this device; the screen reads the lines of the open chat again.
const NoticeLocalLine NoticeKind = "local-line"

const (
	localPrefix     = "localline/"
	maxLocalNotices = 50 // of one chat; the oldest go first
	resetQuiet      = 10 * time.Minute
)

// LocalNotice is one line: its code and the time it was made, in milliseconds.
type LocalNotice struct {
	Code string `json:"c"`
	At   int64  `json:"t"`
	N    uint32 `json:"n"` // tells apart lines of one millisecond
}

func knownLocalCode(code string) bool {
	switch code {
	case LocalSessionReset, LocalCodeVerified, LocalNewDevice, LocalDeviceOff:
		return true
	}
	return false
}

// AddLocalNotice writes a line into the direct chat with peer (hex node ID).
func (a *App) AddLocalNotice(peer, code string) error {
	if !knownLocalCode(code) || len(peer) != 64 {
		return ErrRequest
	}
	if err := a.writeLocalNotice(peer, code); err != nil {
		return err
	}
	a.tell(Notice{Kind: NoticeLocalLine})
	return nil
}

func (a *App) writeLocalNotice(peer, code string) error {
	a.lines.Lock()
	defer a.lines.Unlock()
	held, err := a.scanPrefix(localPrefix+peer+"/", maxLocalNotices+1)
	if err != nil {
		return err
	}
	line := LocalNotice{Code: code, At: a.cfg.Clock.Now().UnixMilli()}
	if len(held) > 0 {
		var last LocalNotice
		if json.Unmarshal(held[len(held)-1].Value, &last) == nil && last.At == line.At {
			line.N = last.N + 1
		}
	}
	raw, err := json.Marshal(line)
	if err != nil {
		return err
	}
	if err := a.cfg.Store.Put([]byte(fmt.Sprintf("%s%s/%016x%08x", localPrefix, peer, line.At, line.N)), raw); err != nil {
		return err
	}
	for i := 0; i <= len(held)-maxLocalNotices; i++ {
		if err := a.cfg.Store.Delete(held[i].Key); err != nil {
			return err
		}
	}
	return nil
}

// LocalNotices are the lines of the direct chat with peer, oldest first.
func (a *App) LocalNotices(peer string) ([]LocalNotice, error) {
	held, err := a.scanPrefix(localPrefix+peer+"/", maxLocalNotices)
	if err != nil {
		return nil, err
	}
	out := make([]LocalNotice, 0, len(held))
	for _, e := range held {
		var n LocalNotice
		if json.Unmarshal(e.Value, &n) == nil {
			out = append(out, n)
		}
	}
	return out, nil
}

func (a *App) dropLocalNotices(peer string) error {
	a.lines.Lock()
	defer a.lines.Unlock()
	held, err := a.scanPrefix(localPrefix+peer+"/", maxLocalNotices+1)
	for _, e := range held {
		if derr := a.cfg.Store.Delete(e.Key); derr != nil && !errors.Is(derr, store.ErrNotFound) {
			return derr
		}
	}
	return err
}

// contactGotDevice writes the line for a contact of ours that is not blocked, and for nobody else.
func (a *App) contactGotDevice(account [32]byte) {
	peer := hex.EncodeToString(account[:])
	if r, err := a.loadContact(peer); err != nil || r.Blocked {
		return
	}
	if err := a.AddLocalNotice(peer, LocalNewDevice); err != nil {
		slog.Warn("app: the line of a new device was not written", "err", err)
	}
}

// SessionRenewed writes the line of a session with a contact set up anew, whichever side asked for it.
// One line stands for the attempts of resetQuiet: the other side may ask again and again.
func (a *App) SessionRenewed(account [32]byte) {
	peer := hex.EncodeToString(account[:])
	if r, err := a.loadContact(peer); err != nil || r.Blocked {
		return
	}
	held, err := a.LocalNotices(peer)
	if n := len(held); err == nil && n > 0 && held[n-1].Code == LocalSessionReset &&
		a.cfg.Clock.Now().UnixMilli()-held[n-1].At < resetQuiet.Milliseconds() {
		return
	}
	if err := a.AddLocalNotice(peer, LocalSessionReset); err != nil {
		slog.Warn("app: the line of a new session was not written", "err", err)
	}
}

// DeviceTurnedOff writes into the chat of each contact that this device was taken out of the account.
// Whoever learns of that calls it.
func (a *App) DeviceTurnedOff() error {
	contacts, err := a.Contacts()
	if err != nil {
		return err
	}
	for _, c := range contacts {
		if err := a.AddLocalNotice(c.Node, LocalDeviceOff); err != nil {
			return err
		}
	}
	return nil
}
