package v2api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/retry"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// CardsKV adapts a store namespace to the card builder's context-aware KV.
type CardsKV struct{ KV store.KV }

// Get reads a record; the bool says whether there was one.
func (k CardsKV) Get(_ context.Context, key []byte) ([]byte, bool, error) {
	v, err := k.KV.Get(key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

// Put writes a record.
func (k CardsKV) Put(_ context.Context, key, value []byte) error { return k.KV.Put(key, value) }

// DeviceKeys loads the device secrets from the sealed store, or makes and keeps them under key: they
// are random, never derived from the account (K1), and a new install is a new device. An ephemeral
// node keeps nothing. The key names stay with the host: a host's records are in place already.
func DeviceKeys(kv store.KV, key string, ephemeral bool) (*identity.Device, error) {
	if ephemeral {
		return identity.NewDevice()
	}
	raw, err := kv.Get([]byte(key))
	if err == nil && len(raw) == 96 {
		return identity.DeviceFromKeys(raw[:32], raw[32:64], raw[64:])
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	dev, err := identity.NewDevice()
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 0, 96)
	err = dev.WithSeed(func(b []byte) error { buf = append(buf, b...); return nil })
	if err == nil {
		err = dev.Handshake().WithPrivate(func(b []byte) error { buf = append(buf, b...); return nil })
	}
	if err == nil {
		err = dev.Masking().WithPrivate(func(b []byte) error { buf = append(buf, b...); return nil })
	}
	if err == nil && len(buf) == 96 {
		err = kv.Put([]byte(key), buf)
	}
	for i := range buf {
		buf[i] = 0
	}
	if err != nil {
		dev.Destroy()
		return nil, err
	}
	return dev, nil
}

// NextDeviceListSeq returns the sequence of the device list to be sealed at now and keeps it under key.
func NextDeviceListSeq(kv store.KV, key string, now time.Time) (uint64, error) {
	var last uint64
	if raw, err := kv.Get([]byte(key)); err == nil {
		last, _ = strconv.ParseUint(string(raw), 10, 64)
	}
	seq := identity.NextDeviceListSeq(last, now)
	return seq, kv.Put([]byte(key), []byte(strconv.FormatUint(seq, 10)))
}

// CardFlags are the card flags of the roles a node takes.
func CardFlags(roles []node.Role) uint32 {
	var flags uint32
	for _, r := range roles {
		switch r {
		case node.RoleRelay:
			flags |= objects.FlagRelay
		case node.RoleDHTServer:
			flags |= objects.FlagDHTServer
		case node.RoleMailbox:
			flags |= objects.FlagMailbox
		case node.RoleExit:
			flags |= objects.FlagExit
		}
	}
	return flags
}

// Visibility decides whether a node's cards are listed: not when its mode hides it, and not when it
// has no listener to name (drafts/reach-card.md §2: it is reached through its entry node only).
func Visibility(hidden bool, listeners []cards.Listener) cards.Visibility {
	if hidden || len(listeners) == 0 {
		return cards.Hidden
	}
	return cards.Visible
}

// ComposeConfig is what a host gives to Compose: a node configuration the host filled with what is
// its own (the listeners, the release keys, the files server), and the app layer's own settings.
// Compose sets the rest, so that every host wires it the same way: the chat events and the lookups
// the mailbox needs, the access manager of a node without a listener, the country.
type ComposeConfig struct {
	// Node has Account, Device, Cards, Store, Clock, Profile, the listeners and whatever else is the
	// host's. Compose sets Chat, ChatEvents, MailboxRelays, ChatContacts, ChatIsContact, Access (unless Access below
	// is set) and, with Files, FilesOnDone.
	Node node.Config
	// Access is the manager of a node with a listener (its invitations); nil: Compose makes the manager
	// of a node without a listener when ReachOnly says the node has none.
	Access *access.Manager
	// ReachOnly: the node has no listener of its own.
	ReachOnly bool
	// AnchorList is a signed anchor list the user has set, beside the one of the build; empty: none.
	AnchorList []byte
	// Country is the user's choice kept by the host: "" automatic, "none", or a two-letter code.
	Country string
	// Dialer wraps the runtime for the link service; nil: the runtime dials.
	Dialer func(rt *node.Runtime) links.Dialer
	// Kick runs after a link was redeemed.
	Kick func()
	// EntryLine is the entry line a new link carries and UseEntry takes the one of a redeemed link
	// (bootstrap-list.md section 5); nil: none.
	EntryLine func() string
	UseEntry  func(ctx context.Context, line string)
	// EntryNeedsConsent: links.Config.EntryNeedsConsent.
	EntryNeedsConsent func(line string) bool
	// ChatDir replaces the DHT as the place accounts are looked up (tests).
	ChatDir chat.Directory
	// SpaceTransports is convsync.Config.Transports. The holds of personal letters are Node.ChatHolds.
	SpaceTransports func(convlog.Conv) []convsync.SpaceTransport
	// Log is for the link service.
	Log *slog.Logger
	// App has the app layer's own settings (Store, Mode, Version, CallPeer, the files and storage ones).
	App app.Config
	// OnIngest runs when a contact's card was taken in.
	OnIngest func()
	// VoiceRooms: the voice rooms' roster comes from the calls.
	VoiceRooms bool
	// FetchFiles: the app takes files from their senders over files/2 streams of the runtime.
	FetchFiles bool

	// Features are the L2 features the node offers in handshakes (node.AppFeatures() for every host).
	Features []uint32
	// PunchNet is the datagram side of hole punching: the socket of the node's listener, or one of its own
	// for a node without a listener (a phone, a desktop that does not listen). Nil: no punching.
	PunchNet node.PunchNetwork
	// Direct says who may learn the node's address. Its Peer is the host's own question; with none
	// Compose asks the app layer (a contact may, nobody else), which is what every host did.
	// Direct replaces Node.Direct: whatever the host put there is overwritten.
	Direct node.DirectPolicy
	// ChatEvents are what the host also wants to hear of the chat: each is called after Compose's own
	// handler (the app layer, the delivery states) and only when set.
	ChatEvents chat.Events
	// OnConfig sees the node configuration Compose made, just before the runtime is built (tests).
	OnConfig func(*node.Config)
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
func Compose(cfg ComposeConfig) (*Composed, error) {
	ncfg := cfg.Node
	acct, dev, builder, st, clk := ncfg.Account, ncfg.Device, ncfg.Cards, ncfg.Store, ncfg.Clock
	if acct == nil || dev == nil || builder == nil || st == nil || clk == nil {
		return nil, errors.New("v2api: a node needs its account, device, cards, store and clock")
	}
	ref := &RuntimeRef{}
	var appMu sync.RWMutex
	var ap *app.App
	getApp := func() *app.App { appMu.RLock(); defer appMu.RUnlock(); return ap }
	states := app.NewChatStatesKV(st.Store("v2/app/delivery"))        // "delivered" survives a restart (STORE-1)
	states.Why, states.Saved = LazyChat{ref}.Why, LazyChat{ref}.Saved // an outbox keeps more than the marks

	// A node without a listener keeps the passes of the contacts who may come in through its entry node
	// and makes the contact link (drafts/reach-card.md §2); a node with one has the manager of its
	// invitations, which the host built.
	mgr := cfg.Access
	if mgr == nil && cfg.ReachOnly {
		var err error
		mgr, err = access.New(access.Config{
			KV: st.Store(access.Namespace), Cards: builder, NoListener: true,
			Accepted: func(nd [32]byte) bool { a := getApp(); return a != nil && a.IsContact(nd) },
			Barred:   func(nd [32]byte) bool { a := getApp(); return a != nil && a.IsBlocked(nd) },
		})
		if err != nil {
			return nil, fmt.Errorf("access manager: %w", err)
		}
	}
	if mgr != nil {
		ncfg.Access = mgr
	}
	ncfg.Chat = true
	host := cfg.ChatEvents
	ncfg.ChatEvents = chat.Events{
		Message: func(in chat.Incoming) error {
			a := getApp()
			if a != nil {
				// a copy or a word of another device of this account: the app's own business, nobody else's
				if own, err := a.TakeFromOwnDevice(context.Background(), in); own {
					return err
				}
			}
			noteHeard(a, in.From, in.Stored) // before the chat changes: its row carries the time
			if s := in.Message.GetCall(); s != nil {
				// a call rings or is missed by the time the relay got it
				if a != nil {
					a.OnCallSignalFrom(in.From, in.Device, s, in.Stored)
				}
			} else if a != nil && devlink.IsLetter(in.Message.GetText()) && a.TakeLinkLetter(in.From, in.Message.GetText()) {
				// a service letter of a device link, for a node that waits for one (a guest): never written down or shown.
				// On any other node the same text is an ordinary message of a stranger.
			} else if a != nil {
				// not written down: the error goes back to chat, which does not acknowledge it
				if _, err := a.TakeIncoming(app.WithStored(context.Background(), in.Stored), in.From, in.Message); err != nil {
					return err
				}
			}
			if host.Message != nil {
				return host.Message(in)
			}
			return nil
		},
		Status: func(id [16]byte, state chat.State) {
			states.OnStatus(id, state)
			if host.Status != nil {
				host.Status(id, state)
			}
		},
		Control: func(from [32]byte, c *chatpb.Control) {
			if a := getApp(); a != nil {
				a.OnControl(from, c)
			}
			if host.Control != nil {
				host.Control(from, c)
			}
		},
		Renewed: func(nd [32]byte) {
			if a := getApp(); a != nil {
				a.SessionRenewed(nd)
			}
			if host.Renewed != nil {
				host.Renewed(nd)
			}
		},
	}
	// direct paths: the features, the punch socket and who may learn the node's address
	if cfg.Features != nil {
		ncfg.Features = cfg.Features
	}
	if cfg.PunchNet != nil {
		ncfg.PunchNet = cfg.PunchNet
	}
	if ncfg.Direct = cfg.Direct; ncfg.Direct.Peer == nil {
		ncfg.Direct.Peer = func(nd [32]byte) bool {
			a := getApp()
			return a != nil && a.MayLearnAddress(nd)
		}
	}
	ncfg.MailboxRelays = func() [][32]byte { return MailboxRelays(ref.Get()) }
	ncfg.ChatContacts = func() [][32]byte { return ContactNodes(getApp()) }
	ncfg.ChatIsContact = func(nd [32]byte) bool { a := getApp(); return a != nil && a.IsContact(nd) }
	ncfg.ChatIsBlocked = func(nd [32]byte) bool { a := getApp(); return a != nil && a.IsBlocked(nd) }
	ncfg.ChatMembers = lazyMembers{getApp}
	if ncfg.Files {
		ncfg.FilesOnDone = func(fid [16]byte, nd [32]byte) {
			if a := getApp(); a != nil {
				a.FileServed(fid, nd)
			}
		}
	}
	if cfg.OnConfig != nil {
		cfg.OnConfig(&ncfg)
	}
	rt, err := node.New(ncfg)
	if err != nil {
		return nil, fmt.Errorf("node: %w", err)
	}
	// the signed anchor lists of the build and of the settings; the newest good one counts
	if err := bootstrap.ApplyAnchorLists(rt, bootstrap.ReleaseKeys, rt.Clock().Now(), bootstrap.BuiltinAnchorsRaw(), cfg.AnchorList); err != nil && cfg.Log != nil {
		cfg.Log.Warn("anchors: a list is not usable", "err", err)
	}
	// The user's country choice outranks GeoIP. "none" leaves the policy on the unknown row.
	if cfg.Country != "" {
		rt.SetCountry(cfg.Country)
	}
	ref.Set(rt)
	rt.OnMeetStale(func(contact node.NodeID) {
		if a := getApp(); a != nil {
			a.OnMeetStale([32]byte(contact))
		}
	})

	var dialer links.Dialer = rt
	if cfg.Dialer != nil {
		dialer = cfg.Dialer(rt)
	}
	lcfg := links.Config{Cards: builder, Dialer: dialer, Clock: rt.Clock(), Log: cfg.Log,
		EntryLine: cfg.EntryLine, UseEntry: cfg.UseEntry,
		EntryNeedsConsent: cfg.EntryNeedsConsent, Intros: rt, LinkCards: rt}
	if mgr != nil {
		lcfg.Inviter = mgr
	}
	svc, err := links.New(lcfg)
	if err != nil {
		return nil, fmt.Errorf("links: %w", err)
	}
	ln := Links{Service: svc, Ref: ref, Kick: cfg.Kick}

	// the conversation engine, the groups and the app layer over them
	pub, _ := AccountPub(acct.Public())
	sign := acct.Sign
	ids, err := store.NewIDs(acct.StorageKey())
	if err != nil {
		return nil, err
	}
	book, err := app.NewGroupBook(app.BookConfig{Pub: pub, Sign: sign, Store: st.Store("v2/app/groups"), Clock: rt.Clock()})
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	directory := Directory{Ref: ref, Self: acct.NodeID(), Own: pub, Lookup: cfg.ChatDir}
	eng, err := convsync.New(convsync.Config{
		Pub: pub, Sign: sign, Store: st.Store("v2/app/convs"), IDs: ids,
		Rules: book.Rules(), Groups: book.Conv, Members: book.Members, SharedGroups: book.SharedGroups,
		Net: states.Wrap(LazyChat{ref}), Own: LazyChat{ref}, Dir: directory, Now: rt.Clock().Now,
		Letters: LazyChat{ref}, Transports: cfg.SpaceTransports, Joined: func() []convlog.Conv { return book.SharedGroups(pub) },
		Live: func(account [32]byte) bool { r := ref.Get(); return r != nil && r.HasSession(node.NodeID(account)) },
		CardOf: func(anchor [32]byte, hs []byte) []byte {
			if r := ref.Get(); r != nil {
				return r.AnchorCardOf(anchor, hs)
			}
			return nil
		},
		Waits: states.Awaits, Waited: states.Awaited, Jitter: retry.Jitter,
		TakeCard: func(envelope []byte, anchor [32]byte, hs []byte) bool {
			r := ref.Get()
			return r != nil && r.TakeAnchorCard(envelope, anchor, hs)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("conversations: %w", err)
	}
	rt.OnNetworkReturn(eng.NetworkReturned)
	wireDevices(eng.Log(), st.Store(DeviceLaneNS), rt.DeviceRole)
	eng.Log().SetDeviceSigner(dev.Sign)
	acfg := cfg.App
	acfg.Runtime, acfg.Links, acfg.Clock = rt, ln, rt.Clock()
	acfg.Self = acct.NodeID()
	acfg.Chat, acfg.DoorSign, acfg.DoorPub = LazyChat{ref}, sign, pub
	acfg.OwnCard = func() ([]byte, bool) {
		ic, err := builder.Current(context.Background(), objects.ScopePeer)
		if err != nil {
			return nil, false
		}
		return ic.Envelope, true
	}
	acfg.IngestCard = func(_ [32]byte, envelope []byte) {
		if rt.IngestPeerCard(envelope) == nil && cfg.OnIngest != nil {
			cfg.OnIngest()
		}
	}
	acfg.Convs, acfg.Groups, acfg.States = eng, book, states
	acfg.Prefs = convsync.NewPrefs(st.Store("v2/app/prefs"))
	acfg.PubOf = directory.Pub
	if ncfg.Files {
		acfg.Files = LazyFiles{ref}
	}
	if cfg.FetchFiles {
		acfg.FileNet = app.FetchOver(func(ctx context.Context, nd [32]byte) (*mux.Stream, error) {
			return rt.OpenFiles(ctx, nd)
		})
	}
	if cfg.VoiceRooms {
		acfg.Voice = app.NewCallVoiceRooms(getApp)
	}
	a, err := app.New(acfg)
	if err != nil {
		return nil, fmt.Errorf("app: %w", err)
	}
	appMu.Lock()
	ap = a
	appMu.Unlock()
	rt.ProtectCards(a.IsContact) // the card book gives up the cards of contacts last (STORE-1)
	a.WatchLinks()
	return &Composed{Runtime: rt, App: a, Ref: ref, States: states, IDs: ids, Book: book, Convs: eng, Links: ln}, nil
}
