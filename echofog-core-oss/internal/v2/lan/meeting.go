package lan

import (
	"errors"
	"sync"
	"time"
)

// maxPending bounds the undecided contacts.
const maxPending = 64

// ErrNoPending says there is no pending contact to confirm (never begun, already decided, or timed out).
var ErrNoPending = errors.New("lan: no pending contact")

// PassRevoker revokes the personal pass the redemption issued. access.Manager.RevokeContact has another
// signature (a context in, a result out): wrap it with RevokerFunc.
type PassRevoker interface {
	RevokeContact(node [32]byte) error
}

// RevokerFunc adapts a function (for example a closure over access.Manager.RevokeContact) to PassRevoker.
type RevokerFunc func(node [32]byte) error

// RevokeContact implements PassRevoker.
func (f RevokerFunc) RevokeContact(node [32]byte) error { return f(node) }

// ContactCommitter turns the pending contact into a contact, or removes it.
type ContactCommitter interface {
	Commit(node [32]byte) error
	Remove(node [32]byte)
}

// MeetingConfig wires a Meeting.
type MeetingConfig struct {
	Now      func() time.Time
	Revoker  PassRevoker
	Contacts ContactCommitter
	// Timeout is how long the user has to compare the digits (60 s, §11.2).
	Timeout time.Duration
}

// Meeting is the local state of the QR meeting (§11.2): after the redemption each side holds the
// other as a pending contact and commits it only when its own user confirms the 6 digits. Nothing
// is sent to the other side. A decline, a mismatch or a timeout removes the pending contact and
// revokes the personal pass that the redemption issued, so a photographed link leaves no access.
type Meeting struct {
	cfg MeetingConfig
	mu  sync.Mutex
	p   map[[32]byte]time.Time
}

// NewMeeting returns a meeting tracker.
func NewMeeting(cfg MeetingConfig) *Meeting {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	return &Meeting{cfg: cfg, p: map[[32]byte]time.Time{}}
}

// Begin records a pending contact and returns the digits to show. binding is the channel binding
// hash of the session both ends already hold.
func (m *Meeting) Begin(node [32]byte, binding []byte) string {
	m.mu.Lock()
	if len(m.p) >= maxPending {
		for n := range m.p { // the oldest decision is the one nobody is waiting for
			delete(m.p, n)
			break
		}
	}
	m.p[node] = m.cfg.Now()
	m.mu.Unlock()
	return Digits(binding)
}

// Confirm commits the contact when the user pressed "match".
func (m *Meeting) Confirm(node [32]byte) error {
	m.mu.Lock()
	at, ok := m.p[node]
	if ok {
		delete(m.p, node)
	}
	m.mu.Unlock()
	if !ok {
		return ErrNoPending
	}
	if m.cfg.Now().Sub(at) >= m.cfg.Timeout {
		m.drop(node)
		return ErrNoPending
	}
	return m.cfg.Contacts.Commit(node)
}

// Decline is "no match" or "cancel".
func (m *Meeting) Decline(node [32]byte) {
	m.mu.Lock()
	_, ok := m.p[node]
	delete(m.p, node)
	m.mu.Unlock()
	if ok {
		m.drop(node)
	}
}

func (m *Meeting) drop(node [32]byte) {
	m.cfg.Contacts.Remove(node)
	if m.cfg.Revoker != nil {
		_ = m.cfg.Revoker.RevokeContact(node)
	}
}

// Sweep removes the pending contacts older than the timeout and returns how many it removed.
func (m *Meeting) Sweep() int {
	now := m.cfg.Now()
	m.mu.Lock()
	var old [][32]byte
	for n, at := range m.p {
		if now.Sub(at) >= m.cfg.Timeout {
			old = append(old, n)
			delete(m.p, n)
		}
	}
	m.mu.Unlock()
	for _, n := range old {
		m.drop(n)
	}
	return len(old)
}

// Pending is the number of undecided contacts.
func (m *Meeting) Pending() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.p)
}
