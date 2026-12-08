package node

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node/cards"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatcrypto "github.com/echofog/echofog-core/internal/v2/chat/crypto"
	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// ChatNamespace is the store namespace of the chat/2 outbox (AD13). The keys and sessions of
// chat/2 live in the namespaces of internal/v2/chat/crypto.
const ChatNamespace = "v2/chat/outbox"

// mailboxLimited says whether the receiver drops its long poll: only in limited mode. Standby, the phone with
// the screen off, keeps it: it is the one thing that wakes the radio there (a suspended node is told apart).
func mailboxLimited(bg Background) bool { return bg == BackgroundLimited }

// mailboxLimitedPoll is how often a node in background=limited mode looks at its queues.
const mailboxLimitedPoll = 5 * time.Minute

// chatTick is how often the outbox is looked at; the pauses between attempts are kept by the
// outbox itself (2 s, 5 s, 15 s, 45 s, then a minute).
const chatTick = 2 * time.Second

// Chat returns the delivery service of chat/2, or nil when Config.Chat is not set.
func (r *Runtime) Chat() *chat.Service {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.chat
}

// chatDirectory is the directory chat/2 and files/2 look accounts up in: Config.ChatDir when set, otherwise the known-data
// directory (card book and kept prekeys first, the device itself next, the DHT last: docs/protocol/v2/chat-addressing.md).
func (r *Runtime) chatDirectory() chat.Directory {
	if r.cfg.ChatDir != nil {
		return r.cfg.ChatDir
	}
	r.knownOnce.Do(func() {
		kd, err := chat.NewKnownDir(chat.KnownDirConfig{
			DHT:    chatDir{r},
			Book:   r.cardBook,
			Link:   r.chatLink(),
			Live:   func(device [32]byte) bool { return r.liveMainSessionExcept(DeviceID(device), nil) != nil },
			Direct: r.directChatAllowed,
			PrekeysHash: func(device [32]byte) []byte {
				if c := r.cardBook.Latest(device); c != nil {
					return c.Body.GetPrekeysHash()
				}
				return nil
			},
			Protected: func(node [32]byte) bool {
				if f := r.protectFn.Load(); f != nil && *f != nil {
					return (*f)(node)
				}
				return false
			},
			MaxAccounts: r.cardBook.MaxCards(),
			KV:          r.cfg.Store.Store(KnownChatNamespace),
			Now:         r.clock.Now,
		})
		if err != nil {
			r.log.Warn("node: chat directory", "err", err)
			return
		}
		r.known = kd
		r.knownUp.Store(kd)
	})
	if r.known == nil {
		return chatDir{r}
	}
	return r.known
}

// chatSessionUp tells chat/2 that a session with a device is up: a prekeys request that found no
// way to it may be tried again at once, and what waits for its account goes now. Through a relay a
// node without a listener has its way to everybody: what waits for anybody goes then
// (drafts/reach-card.md §5.1).
func (r *Runtime) chatSessionUp(peer Peer, relay bool) {
	if kd := r.knownUp.Load(); kd != nil {
		kd.SessionUp([32]byte(peer.Device))
	}
	if relay {
		r.RetryChat(nil)
		return
	}
	account := peer.Node
	r.RetryChat(&account)
}

// RetryChat makes what chat/2 has waiting for an account (nil: for anybody) due at once.
func (r *Runtime) RetryChat(account *NodeID) {
	svc := r.Chat()
	if svc == nil {
		return
	}
	svc.RetryNow((*[32]byte)(account))
}

// KnownChatNamespace is the store namespace of the kept prekeys of chat/2 contacts (chat-addressing.md §3).
const KnownChatNamespace = "v2/chat/known"

// openChatStream opens a chat/2 stream to a device; a handshake that failed on the device's key is reported as
// chat.ErrKeyMismatch so that the directory drops what it kept for the device.
func (r *Runtime) openChatStream(ctx context.Context, device [32]byte) (chat.Stream, error) {
	_, st, err := r.Open(ctx, DeviceID(device), service.Chat, DialOpt{})
	if err != nil {
		return nil, keyMismatch(err)
	}
	return st, nil
}

func (r *Runtime) chatLink() *chat.StreamLink {
	return &chat.StreamLink{Open: r.openChatStream, OpenExisting: r.openChatStreamOfASession}
}

// openChatStreamOfASession opens a chat/2 stream over a session there is, with a path that carries,
// and calls nobody: chat.ErrNotConnected without one. The call is Open's business.
func (r *Runtime) openChatStreamOfASession(ctx context.Context, device [32]byte) (chat.Stream, error) {
	est, err := r.existingSession(ctx, DeviceID(device), DialOpt{})
	if err != nil {
		return nil, chat.ErrNotConnected
	}
	if _, _, active := est.Paths(); !active || est.Session.GoingAway() {
		return nil, chat.ErrNotConnected
	}
	openSvc := r.openSvc
	if openSvc == nil {
		openSvc = service.Open
	}
	st, err := openSvc(ctx, est.Session, r.services.Policy(toChoices(est.Services)), service.Chat)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", chat.ErrNotConnected, err)
	}
	return st, nil
}

// chatDir looks up contacts through the DHT client, which exists only after Start.
type chatDir struct{ r *Runtime }

func (d chatDir) Resolve(ctx context.Context, n [32]byte) (*dht.Resolved, error) {
	cl := d.r.DHT()
	if cl == nil {
		return nil, errors.New("node: the DHT client is not running")
	}
	return cl.Resolve(ctx, n)
}

// registerChat registers chat/2 (T7.1/T7.2) when Config.Chat is set: BUNDLE_GET and DELIVER are
// served, the device's prekeys/2 go into the DHT records the node publishes and into its cards, and
// the outbox runs. Without the flag the service is not offered and peers get UNSUPPORTED.
func (r *Runtime) registerChat() {
	if !r.cfg.Chat {
		return
	}
	spec, ok := service.Builtin(service.Chat)
	if !ok {
		return
	}
	ids, err := store.NewIDs(r.cfg.Account.StorageKey())
	if err != nil {
		r.log.Warn("node: chat ids", "err", err)
		return
	}
	cr, err := chatcrypto.New(chatcrypto.Config{Device: r.cfg.Device, Store: r.cfg.Store.Store, IDs: ids, Now: r.clock.Now})
	if err != nil {
		ids.Close()
		r.log.Warn("node: chat keys", "err", err)
		return
	}
	cfg := chat.ServiceConfig{
		Self: chat.Self{
			Node:      [32]byte(r.identity.NodeID),
			Device:    [32]byte(r.identity.DeviceID),
			Account:   r.cfg.Account.Public(),
			DeviceKey: r.cfg.Device.Public(),
		},
		Crypto:   cr,
		Dir:      r.chatDirectory(),
		Link:     r.chatLink(),
		Store:    r.cfg.Store.Store(ChatNamespace),
		Now:      r.clock.Now,
		Events:   r.cfg.ChatEvents,
		Revoked:  r.cardBook.Revoked,
		OwnPeers: ownPeers{r},
		OwnCarry: r.carryContactList,
		OwnDevices: func() (out [][32]byte) {
			for _, d := range r.AccountDevices() {
				if k, err := keys.Parse(d.Key); err == nil && !d.This {
					out = append(out, k.ID())
				}
			}
			return out
		},
		Renews: r.cfg.ChatIsContact,

		IsContact: r.cfg.ChatIsContact,
		IsBlocked: r.cfg.ChatIsBlocked,
		Holds:     r.cfg.ChatHolds,
	}
	if r.cfg.ChatMail != nil {
		cfg.Mail = r.cfg.ChatMail
	}
	var (
		sender  *mailbox.Sender
		mailDir *chat.KVMailDirectory
	)
	if r.cfg.MailboxRelays != nil {
		// the queues contacts announce, and the mail client that uses them (T7.4)
		mailDir = &chat.KVMailDirectory{KV: r.cfg.Store.Store("v2/chat/mail"), IDs: ids}
		cfg.MailDir = mailDir
		sender = &mailbox.Sender{Dial: mailboxDialer{r: r, opts: func(device [32]byte) DialOpt {
			return r.clientDialOpt(device)
		}}}
		if cfg.Mail == nil {
			via := r.cfg.MailboxVia
			if via == nil {
				via = r.cfg.MailboxRelays
			}
			r.mailOut = &chat.MailboxMail{Unnamed: r.depositUnnamed, Sender: sender, Dir: mailDir, Via: via, HS: r.relayHandshakeKey, Named: r.namedRelay, Now: r.clock.Now,
				Prefer: r.preferForwarders, SingleHop: r.singleHop}
			cfg.Mail = r.mailOut
		}
	}
	cfg.Events.Message = r.ownWires(cfg.Events.Message)   // cards and lists of the own devices (ownchannel.go)
	cfg.Intro, cfg.CardHash = r.chatIntro, r.chatCardHash // the account card (card.go)
	cfg.Introducing = r.linkIntroduced
	if kd, ok := cfg.Dir.(*chat.KnownDir); ok && mailDir != nil {
		cfg.Addresses = introAddresses{r: r, known: kd, announced: mailDir}
	}
	svc, err := chat.NewService(cfg)
	if err != nil {
		cr.Close()
		ids.Close()
		r.log.Warn("node: chat service", "err", err)
		return
	}
	if r.cfg.ChatMembers != nil {
		// before the mailbox is read: a letter to a member must find its handler
		if err := svc.SetMembers(chat.MemberSelf{Device: r.cfg.Device, Devices: r.currentDeviceList}, r.cfg.ChatMembers); err != nil {
			r.log.Warn("node: letters to members", "err", err)
		}
	}
	srv := chat.New(chat.Config{Bundles: cr, Receiver: svc, Now: r.clock.Now})
	r.Register(spec, func(ctx context.Context, p Peer, st *mux.Stream) {
		srv.Handle(ctx, chat.Peer{SID: p.SID, Node: p.Node, Device: p.Device, Path: p.Path, Remote: p.Remote, PassKey: r.passKeyOf(p.SID)}, st)
	})
	r.mu.Lock()
	r.chat, r.chatKeys = svc, cr
	r.mu.Unlock()
	r.chatPrekeys() // the cards carry the hash from the first one

	var recv *mailbox.Receiver
	if r.cfg.MailboxRelays != nil {
		// the queues of every role on the two anchors of the account, one long poll on each
		chooser := r.anchorChooser()
		recv, err = mailbox.NewReceiver(mailbox.ReceiverConfig{
			Store:     r.cfg.Store.Store("v2/mailbox/client"),
			Dial:      r.ownAnchorDialer(),
			Anchors:   chooser.Choose,
			Reachable: chooser.Report,
			Now:       r.clock.Now,
			// the letters of one answer together: a call signal among them goes first
			HandleBatch: mailBatch(svc),
			Handling: func(role mailbox.QueueRole, name string, blob []byte) {
				r.linkFetched(role, name, blob)
				r.ownFetched(role, name, blob)
			},
			Taken:     r.linkTaken(svc), // a used personal link ends (card.go)
			Announce:  func(mailbox.QueueRef) { r.announceQueues() },
			Limited:   func() bool { return mailboxLimited(r.Background()) },
			Suspended: func() bool { return r.Background() == BackgroundSuspended },
			Wait:      r.cfg.MailboxWait,
			Standby:   func() bool { return r.Background() == BackgroundStandby },
		})
		if err != nil {
			r.log.Warn("node: mailbox receiver", "err", err)
			recv = nil
		}
		r.mu.Lock()
		r.mailRecv = recv
		r.mu.Unlock()
	}

	if r.mailOut != nil {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.keepForwarders()
		}()
	}

	if recv != nil {
		// The long polls have their own goroutines: they must not hold up the outbox. In
		// background=limited mode the receiver looks only every few minutes, without a long-poll;
		// WakeMailbox ends its pauses.
		r.wg.Add(3)
		go func() {
			defer r.wg.Done()
			recv.Run(r.ctx)
		}()
		go func() {
			defer r.wg.Done()
			r.keepAnchorCards(recv)
		}()
		go func() {
			defer r.wg.Done()
			for {
				select {
				case <-r.ctx.Done():
					return
				case <-time.After(fetchPause(0, false, r.Background())):
				case <-r.mailWake:
					recv.Wake()
				}
				if r.Background() != BackgroundSuspended {
					r.announceQueues() // a contact that came after the queue was made
				}
			}
		}()
	}

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		defer func() { svc.Wait(); cr.Close(); ids.Close() }()
		t := time.NewTicker(chatTick)
		defer t.Stop()
		own := time.NewTicker(ownDevicesTick)
		defer own.Stop()
		for {
			select {
			case <-r.ctx.Done():
				return
			case <-own.C:
				if r.Background() != BackgroundSuspended {
					r.OwnDevicesTick()
				}
			case <-t.C:
				svc.Dispatch(r.ctx) // the timer does not wait: nobody stands behind those who are away
			case <-svc.Woken():
				svc.Dispatch(r.ctx) // a letter was queued or a way came: now, not at the next tick
			}
		}
	}()
}

// announceQueues tells the contacts that do not know it yet where this node receives mail while it is
// away: the private queue on the preferred anchor. The queue was announced when it was made, to
// whoever was a contact then; a contact that came later learns of it here. One queue is announced
// because chat/2 remembers one queue for each contact; the others are told with anchors/1.
func (r *Runtime) announceQueues() {
	svc, recv := r.Chat(), r.mailReceiver()
	if svc == nil || recv == nil {
		return
	}
	if q := recv.Queues(); len(q) > 0 {
		r.announceTo(svc, q[0])
	}
}

// announceTo tells the contacts of q, with the card of its relay so that a contact whose book lacks
// the relay can still deposit.
func (r *Runtime) announceTo(svc *chat.Service, q mailbox.QueueRef) {
	var contacts [][32]byte
	if r.cfg.ChatContacts != nil {
		contacts = r.cfg.ChatContacts()
	}
	var card []byte
	if rc := r.cardBook.Latest(q.Relay); rc != nil {
		card = rc.Env.Raw
	}
	svc.AnnounceQueueTo(contacts, q, card)
}

func (r *Runtime) mailReceiver() *mailbox.Receiver {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.mailRecv
}

// chatPrekeys returns the device's current prekeys/2 for the DHT records and keeps the hash in the
// cards (objects.md 3, 5) in step with it. It is nil without chat/2.
func (r *Runtime) chatPrekeys() []byte {
	r.mu.Lock()
	cr := r.chatKeys
	r.mu.Unlock()
	if cr == nil {
		return nil
	}
	raw, err := cr.Prekeys()
	if err != nil {
		r.log.Warn("node: chat prekeys", "err", err)
		return nil
	}
	h := sha256.Sum256(raw)
	if err := r.cfg.Cards.SetPrekeysHash(h[:]); err != nil {
		r.log.Warn("node: prekeys hash for the cards", "err", err)
	}
	return raw
}

// mailboxItems counts the items this node's mailbox relay holds in private queues (tests).
func (r *Runtime) mailboxItems() int {
	if r.mailSrv == nil {
		return -1
	}
	return r.mailSrv.PrivateItems()
}

// relayHandshakeKey is the handshake key of a mailbox relay: from the card this node knows, or from the
// relay card the contact announced.
func (r *Runtime) relayHandshakeKey(relay [32]byte, card []byte) ([]byte, error) {
	if c := r.cardBook.Latest(relay); c != nil {
		return c.HsKey.Key(), nil
	}
	if len(card) > 0 {
		c, err := objects.VerifyCard(card, r.clock.Now())
		if err == nil && c.DeviceID == relay {
			return c.HsKey.Key(), nil
		}
	}
	return nil, unknownAnchor(relay)
}

// namedRelay is the mailbox relay that the record of a member names by node ID and handshake key:
// by the card the node holds, the way the anchors of a contact are found (targets), and else by the
// card the record offers, which is verified and kept.
func (r *Runtime) namedRelay(node [32]byte, hs, offered []byte) ([32]byte, []byte, bool) {
	if len(hs) != 32 {
		return [32]byte{}, nil, false
	}
	named := SignedAnchor{Node: node, HS: [32]byte(hs)}
	c := cardOfListed(r.cardBook.LatestCards(0), named)
	if c == nil {
		if len(offered) == 0 || len(offered) > convlog.MaxAnchorCard {
			r.wantAnchorDHT(node, hs) // no card in the record either: the DHT is asked, the letter waits
			return [32]byte{}, nil, false
		}
		got := r.takeAnchorCard(offered, named)
		if got == nil {
			r.wantAnchorDHT(node, hs)
			return [32]byte{}, nil, false
		}
		c = got
	}
	return c.DeviceID, c.Env.Raw, true
}

// anchorTimers keep a session with an anchor: a keepalive every 15 s, and a PING without an answer
// for max(3 s, 3 × RTT) gives the path up.
var anchorTimers = mux.Timers{KeepaliveMin: 15 * time.Second, KeepaliveMax: 15 * time.Second, PongMin: 3 * time.Second}

// clientDialOpt is the dial options of the mailbox client: the timers of a session with an anchor;
// the rest is left empty in production (the card book decides), a test sets it (in-memory carriers).
func (r *Runtime) clientDialOpt(device [32]byte) DialOpt {
	r.mu.Lock()
	f := r.mailboxClientOpts
	r.mu.Unlock()
	var opt DialOpt
	if f != nil {
		opt = f(device)
	}
	opt.Timers = anchorTimers
	return opt
}

// nextFetchPause is the pause after a round of the fetch loop: a second after a success, doubling after
// each failure up to five minutes, and five minutes in background=limited mode.
func nextFetchPause(prev time.Duration, failed, limited bool) time.Duration {
	switch {
	case limited:
		return mailboxLimitedPoll
	case !failed:
		return time.Second
	case prev < time.Second:
		return 2 * time.Second
	case prev >= mailboxLimitedPoll/2:
		return mailboxLimitedPoll
	}
	return 2 * prev
}

// directChatAllowed says whether a send may open a direct connection to a contact (BUNDLE_GET): the same condition as a
// call dial. It is false behind a proxy or in anonymous mode (the call route is then relay), with a relay-only call route,
// and while the background is suspended.
func (r *Runtime) directChatAllowed() bool {
	if r.egress != nil || r.CallRoute() == route.Relay || r.Background() == BackgroundSuspended {
		return false
	}
	// an anonymous node opens no direct connection (the same rule as a whisper): checked here as well as through the
	// call route, so that a relay mode added later cannot reach a contact directly for a send
	return r.cfg.Cards == nil || r.cfg.Cards.Visibility() != cards.Anonymous
}

// keyMismatch marks an Open error that says the device behind the address is not the one asked for (another device ID, or its
// handshake key bound to another device) as chat.ErrKeyMismatch; an invalid or expired card of the peer is not a mismatch.
func keyMismatch(err error) error {
	if errors.Is(err, handshake.ErrDeviceMismatch) || errors.Is(err, handshake.ErrKeyBinding) {
		return fmt.Errorf("%w: %v", chat.ErrKeyMismatch, err)
	}
	return err
}
