// Package entrymem keeps the few nodes this node has itself reached through sources it trusts, to
// come back to the network through them when no entry node answers.
package entrymem

import (
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// Roles and limits.
const (
	RoleEntry   = "entry"
	RoleMailbox = "mailbox"
	Max         = 64
	TTL         = 30 * 24 * time.Hour
)

// KV is what the memory needs of the profile store.
type KV interface {
	Get(key []byte) ([]byte, error)
	Put(key, value []byte) error
}

// Remembered is one node as the window shows it.
type Remembered struct {
	Device [32]byte
	Role   string
	LastOK time.Time
	Fails  int
}

// Memory is the list. It is safe for concurrent use.
type Memory struct{}

// Open reads the list kept in kv.
func Open(kv KV, now func() time.Time) *Memory { return &Memory{} }

// Note records that a session with a node of a trusted source is up.
func (m *Memory) Note(c *objects.Card, role string) {}

// Failed records a dial that brought nothing.
func (m *Memory) Failed(device [32]byte) {}

// Forget removes a node.
func (m *Memory) Forget(device [32]byte) {}

// List is what is kept, best first.
func (m *Memory) List() []Remembered { return nil }

// Cards are the cards that can be dialed, best first.
func (m *Memory) Cards() []*objects.Card { return nil }
