// Package v2api holds what the desktop facade (pkg/api/node) and the phone binding (mobile) both
// build a protocol-2 node from. It depends on internal/v2 only: not on pkg/node, not on the facade,
// not on the protocol-1 packages (boundary_test.go).
package v2api

import (
	"context"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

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
	rt := l.Ref.Get()
	if rt == nil || rt.Chat() == nil {
		return [16]byte{}, errors.New("chat is not running")
	}
	return rt.Chat().Send(ctx, to, m)
}

// SendSpace sends news of a space through the runtime's chat service: over an open session at once.
func (l LazyChat) SendSpace(ctx context.Context, to [32]byte, m *chatpb.PersonalMessageProto) ([16]byte, error) {
	rt := l.Ref.Get()
	if rt == nil || rt.Chat() == nil {
		return [16]byte{}, errors.New("chat is not running")
	}
	return rt.Chat().SendSpace(ctx, to, m)
}

var _ app.SpaceSendNet = LazyChat{}

// SendCall queues a call signal through the runtime's chat service.
func (l LazyChat) SendCall(to [32]byte, c *chatpb.CallSignal) ([16]byte, error) {
	rt := l.Ref.Get()
	if rt == nil || rt.Chat() == nil {
		return [16]byte{}, errors.New("chat is not running")
	}
	return rt.Chat().SendCall(to, c)
}

// SendOwn writes to the other devices of this account; nothing goes when the chat is not running.
func (l LazyChat) SendOwn(m *chatpb.PersonalMessageProto, life time.Duration) int {
	if rt := l.Ref.Get(); rt != nil && rt.Chat() != nil {
		return rt.Chat().SendOwn(m, life)
	}
	return 0
}

// SendOwnTo writes to one other device of this account; false when the chat is not running.
// SendOwnLow implements the optional part of convsync.Own for copies of what came in.
func (l LazyChat) SendOwnLow(m *chatpb.PersonalMessageProto, life time.Duration) int {
	if rt := l.Ref.Get(); rt != nil && rt.Chat() != nil {
		return rt.Chat().SendOwnLow(m, life)
	}
	return 0
}

func (l LazyChat) SendOwnTo(dev [32]byte, m *chatpb.PersonalMessageProto, life time.Duration) bool {
	rt := l.Ref.Get()
	return rt != nil && rt.Chat() != nil && rt.Chat().SendOwnTo(dev, m, life)
}

// AskAddress asks an account for its current address through its recovery queue.
func (l LazyChat) AskAddress(ctx context.Context, to [32]byte) {
	if rt := l.Ref.Get(); rt != nil && rt.Chat() != nil {
		rt.Chat().AskAddress(ctx, to)
	}
}

// SendMember deposits a letter into the queue of a member of a space.
func (l LazyChat) SendMember(ctx context.Context, to chat.MemberAddress, m *chatpb.PersonalMessageProto) error {
	rt := l.Ref.Get()
	if rt == nil || rt.Chat() == nil {
		return errors.New("chat is not running")
	}
	return rt.Chat().SendMember(ctx, to, m)
}

// lazyMembers hands the letters of the members of spaces to the app once it is there.
type lazyMembers struct{ app func() *app.App }

func (l lazyMembers) Member(pub [32]byte) bool {
	a := l.app()
	return a != nil && a.SpaceLetters().Member(pub)
}

func (l lazyMembers) TakeMember(ctx context.Context, pub [32]byte, m *chatpb.PersonalMessageProto) error {
	a := l.app()
	if a == nil {
		return errors.New("the app is not running") // the letter stays in the mailbox
	}
	return a.SpaceLetters().TakeMember(ctx, pub, m)
}

// RetryLetters passes on that a card of an anchor came: letters to members may wait for it.
func (l lazyMembers) RetryLetters() {
	if a := l.app(); a != nil {
		a.SpaceLetters().RetryLetters()
	}
}

func (l lazyMembers) Reach(ctx context.Context, node [32]byte) {
	if a := l.app(); a != nil {
		a.SpaceLetters().Reach(ctx, node)
	}
}

// Status says where a message of ours is: the app does not queue a copy of one that still waits.
func (l LazyChat) Status(id [16]byte) (chat.State, bool) {
	rt := l.Ref.Get()
	if rt == nil || rt.Chat() == nil {
		return 0, false
	}
	return rt.Chat().Status(id)
}

// ForgetIntro drops how an account introduced itself, as of a dismissed stranger.
func (l LazyChat) ForgetIntro(nd [32]byte) {
	if rt := l.Ref.Get(); rt != nil && rt.Chat() != nil {
		rt.Chat().ForgetIntro(nd)
	}
}

// Why says why a message of ours is stale or given up, "" when not known.
func (l LazyChat) Why(id [16]byte) string {
	if rt := l.Ref.Get(); rt != nil && rt.Chat() != nil {
		_, why, _ := rt.Chat().Detail(id)
		return why
	}
	return ""
}

// Saved is the state and the reason the chat service holds for a message of ours.
func (l LazyChat) Saved(id [16]byte) (chat.State, string, bool) {
	if rt := l.Ref.Get(); rt != nil && rt.Chat() != nil {
		return rt.Chat().Detail(id)
	}
	return 0, "", false
}

// LazyFiles adds shares to the files/2 server of the runtime once it runs.
type LazyFiles struct{ Ref *RuntimeRef }

// ErrNoFiles is what a share gets while the files server does not run.
var ErrNoFiles = errors.New("files are not running")

// Add adds a share to the files server.
func (l LazyFiles) Add(s files.Share) error {
	if rt := l.Ref.Get(); rt != nil && rt.Files() != nil {
		return rt.Files().Add(s)
	}
	return ErrNoFiles
}

// Remove takes a share away.
func (l LazyFiles) Remove(fid [16]byte) {
	if rt := l.Ref.Get(); rt != nil && rt.Files() != nil {
		rt.Files().Remove(fid)
	}
}

// Directory finds the account key behind a node ID: the card book first (every session and every
// knock answer puts the device list there), then the DHT.
type Directory struct {
	Ref  *RuntimeRef
	Self [32]byte
	Own  [32]byte
	// Lookup stands for the DHT when the chat directory is replaced (tests only): the real one learns
	// an account into the card book on the way, so it needs no second look.
	Lookup chat.Directory
}

// Pub is the account key behind a node ID.
func (d Directory) Pub(ctx context.Context, nd [32]byte) ([32]byte, error) {
	if nd == d.Self {
		return d.Own, nil
	}
	rt := d.Ref.Get()
	if rt == nil {
		return [32]byte{}, errors.New("runtime is not running")
	}
	if dl := rt.Cards().Devices(node.NodeID(nd)); dl != nil {
		if pub, ok := AccountPub(dl.Account); ok {
			return pub, nil
		}
	}
	var dir chat.Directory = d.Lookup
	if dir == nil {
		if cl := rt.DHT(); cl != nil {
			dir = cl
		}
	}
	if dir != nil {
		res, err := dir.Resolve(ctx, nd)
		if err != nil {
			return [32]byte{}, err
		}
		if res.Devices != nil {
			if pub, ok := AccountPub(res.Devices.Account); ok {
				return pub, nil
			}
		}
	}
	return [32]byte{}, errors.New("account key is unknown")
}

// AccountPub is the key inside an account's public form (a kind byte, then the key).
func AccountPub(a []byte) ([32]byte, bool) {
	var pub [32]byte
	if len(a) != 1+len(pub) {
		return pub, false
	}
	copy(pub[:], a[1:])
	return pub, true
}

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
	peer, err := l.Service.Redeem(ctx, link)
	if err != nil {
		return peer, err
	}
	if rt := l.Ref.Get(); rt != nil {
		if pv, e := l.Service.Open(link); e == nil && pv.Card != nil && pv.Card.Env != nil {
			_ = rt.IngestPeerCard(pv.Card.Env.Raw)
		}
	}
	if l.Kick != nil {
		l.Kick()
	}
	return peer, nil
}

// MailboxRelays lists the connected relays that keep queues (the mailbox role).
func MailboxRelays(rt *node.Runtime) [][32]byte {
	if rt == nil {
		return nil
	}
	var out [][32]byte
	for _, c := range rt.RelayCandidates() {
		if c.Connected && c.Flags&objects.FlagMailbox != 0 {
			out = append(out, [32]byte(c.Device))
		}
	}
	return out
}

// ContactNodes lists the contacts' node IDs (the accounts told about a new queue).
func ContactNodes(a *app.App) [][32]byte {
	if a == nil {
		return nil
	}
	cs, err := a.Contacts()
	if err != nil {
		return nil
	}
	var out [][32]byte
	for _, c := range cs {
		if b, err := hex.DecodeString(c.Node); err == nil && len(b) == 32 {
			out = append(out, [32]byte(b))
		}
	}
	return out
}
