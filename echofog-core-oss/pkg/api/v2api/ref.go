// Package v2api holds what the desktop facade (pkg/api/node) and the phone binding (mobile) both
// build a protocol-2 node from. It depends on internal/v2 only: not on pkg/node, not on the facade,
// not on the protocol-1 packages (boundary_test.go).
package v2api

import (
	"context"
	"encoding/hex"
	"errors"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

var errNotBuilt = errors.New("v2api: not built yet")

// RuntimeRef is the runtime, set once node.New returns: the services are built before it exists and
// reach it through this reference.
type RuntimeRef struct {
	mu sync.RWMutex
	rt *node.Runtime
}

// Get is the runtime, or nil before it is set.
func (r *RuntimeRef) Get() *node.Runtime { r.mu.RLock(); defer r.mu.RUnlock(); return r.rt }

// Set keeps the runtime.
func (r *RuntimeRef) Set(rt *node.Runtime) { r.mu.Lock(); r.rt = rt; r.mu.Unlock() }

// LazyChat sends through the chat service of the runtime once it runs (the service exists after Start).
type LazyChat struct{ Ref *RuntimeRef }

// Send sends a personal message through the runtime's chat service.
func (l LazyChat) Send(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	return [16]byte{}, errNotBuilt
}

// Status says where a message of ours is: the app does not queue a copy of one that still waits.
func (l LazyChat) Status(id [16]byte) (chat.State, bool) { return 0, false }

// LazyFiles adds shares to the files/2 server of the runtime once it runs.
type LazyFiles struct{ Ref *RuntimeRef }

// ErrNoFiles is what a share gets while the files server does not run.
var ErrNoFiles = errors.New("files are not running")

// Add adds a share to the files server.
func (l LazyFiles) Add(s files.Share) error { return errNotBuilt }

// Remove takes a share away.
func (l LazyFiles) Remove(fid [16]byte) {}

// Directory finds the account key behind a node ID: the card book first (every session and every
// knock answer puts the device list there), then the DHT.
type Directory struct {
	Ref  *RuntimeRef
	Self [32]byte
	Pub  [32]byte
	// Lookup stands for the DHT when the chat directory is replaced (tests only): the real one learns
	// an account into the card book on the way, so it needs no second look.
	Lookup chat.Directory
}

// PubOf is the account key behind a node ID.
func (d Directory) PubOf(ctx context.Context, nd [32]byte) ([32]byte, error) {
	return [32]byte{}, errNotBuilt
}

// AccountPub is the key inside an account's public form (a kind byte, then the key).
func AccountPub(a []byte) ([32]byte, bool) { return [32]byte{}, false }

// Links keeps the card of a redeemed link in the card book, so that the first session with its owner
// can start and the account key behind a contact is known without a lookup in the DHT.
type Links struct {
	*links.Service
	Ref *RuntimeRef
	// Kick runs after a link was redeemed (the routing table has a peer now); nil: nothing.
	Kick func()
}

// Redeem redeems a link and hands its card to the runtime.
func (l Links) Redeem(ctx context.Context, link string) (node.Peer, error) {
	return node.Peer{}, errNotBuilt
}

// MailboxRelays lists the connected relays that keep queues (the mailbox role).
func MailboxRelays(rt *node.Runtime) [][32]byte { return nil }

// ContactNodes lists the contacts' node IDs (the accounts told about a new queue).
func ContactNodes(a *app.App) [][32]byte { return nil }

var (
	_ = hex.EncodeToString
	_ = objects.FlagMailbox
)
