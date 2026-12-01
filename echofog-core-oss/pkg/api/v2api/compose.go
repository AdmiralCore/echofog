package v2api

import (
	"context"
	"log/slog"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// CardsKV adapts a store namespace to the card builder's context-aware KV.
type CardsKV struct{ KV store.KV }

// Get reads a record; the bool says whether there was one.
func (k CardsKV) Get(_ context.Context, key []byte) ([]byte, bool, error) {
	return nil, false, errNotBuilt
}

// Put writes a record.
func (k CardsKV) Put(_ context.Context, key, value []byte) error { return errNotBuilt }

// DeviceKeys loads the device secrets from the sealed store, or makes and keeps them under key: they
// are random, never derived from the account (K1), and a new install is a new device. An ephemeral
// node keeps nothing. The key names stay with the host: a host's records are in place already.
func DeviceKeys(kv store.KV, key string, ephemeral bool) (*identity.Device, error) {
	return nil, errNotBuilt
}

// NextDeviceListSeq returns the sequence of the device list to be sealed at now and keeps it under key.
func NextDeviceListSeq(kv store.KV, key string, now time.Time) (uint64, error) {
	return 0, errNotBuilt
}

// CardFlags are the card flags of the roles a node takes.
func CardFlags(roles []node.Role) uint32 { return 0 }

// Visibility decides whether a node's cards are listed: not when its mode hides it, and not when it
// has no listener to name (drafts/reach-card.md §2: it is reached through its entry node only).
func Visibility(hidden bool, listeners []cards.Listener) cards.Visibility { return cards.Visible }

// ComposeConfig is what a host gives to Compose: a node configuration the host filled with what is
// its own (the listeners, the release keys, the files server), and the app layer's own settings.
// Compose sets the rest, so that every host wires it the same way: the chat events and the lookups
// the mailbox needs, the access manager of a node without a listener, the country.
type ComposeConfig struct {
	// Node has Account, Device, Cards, Store, Clock, Profile, the listeners and whatever else is the
	// host's. Compose sets Chat, ChatEvents, MailboxRelays, ChatContacts, Access (unless Access below
	// is set) and, with Files, FilesOnDone.
	Node node.Config
	// Access is the manager of a node with a listener (its invitations); nil: Compose makes the manager
	// of a node without a listener when ReachOnly says the node has none.
	Access *access.Manager
	// ReachOnly: the node has no listener of its own.
	ReachOnly bool
	// Country is the user's choice kept by the host: "" automatic, "none", or a two-letter code.
	Country string
	// Dialer wraps the runtime for the link service; nil: the runtime dials.
	Dialer func(rt *node.Runtime) links.Dialer
	// Kick runs after a link was redeemed.
	Kick func()
	// ChatDir replaces the DHT as the place accounts are looked up (tests).
	ChatDir chat.Directory
	// Log is for the link service.
	Log *slog.Logger
	// App has the app layer's own settings (Store, Mode, Version, the files and storage ones).
	App app.Config
	// OnIngest runs when a contact's card was taken in.
	OnIngest func()
	// VoiceRooms: the voice rooms' roster comes from the calls.
	VoiceRooms bool
}

// Composed is what Compose built.
type Composed struct {
	Runtime *node.Runtime
	App     *app.App
	Ref     *RuntimeRef
	States  *app.ChatStates
	IDs     *store.IDs
	Book    *app.GroupBook
	Convs   *convsync.Engine
	Links   Links
}

// Compose builds the runtime and the app layer over it.
func Compose(cfg ComposeConfig) (*Composed, error) { return nil, errNotBuilt }
