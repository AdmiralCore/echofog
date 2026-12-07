package node

// The full link behind a short one (objects.md §10.4): it lies in a kept queue on an anchor of its
// owner, named and read by the token of the link.

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// ErrNoLinkCard is an anchor that answers and has no card for the link: revoked or ended.
var ErrNoLinkCard = errors.New("node: the anchor has no card of the link")

const (
	linkCardNS   = "v2/node/linkcard"
	linkCardDays = 14
	// linkCardRoll is the age at which a link gets a new queue: a link handed out lives at least
	// linkCardDays minus this.
	linkCardRoll = 7 * 24 * time.Hour
	// linkCardAgain is how long a card put is not put again.
	linkCardAgain   = 24 * time.Hour
	linkCardTimeout = 8 * time.Second
)

// linkCardQueue is a kept queue made for the link of a name.
type linkCardQueue struct {
	Token   []byte `json:"token"`
	Relay   []byte `json:"relay"` // device ID of the anchor
	Sum     []byte `json:"sum"`
	Made    int64  `json:"made"`
	Put     int64  `json:"put"`
	Revoked bool   `json:"revoked,omitempty"` // to be emptied when the anchor answers
}

// linkCardKeys is the queue and the key that reads it, both from the token.
func linkCardKeys(token []byte) (queue []byte, signer *keys.Signer, err error) {
	queue, err = hkdf.Key(sha256.New, token, nil, "echofog/link2/card-queue", mailbox.QueueSize)
	if err != nil {
		return nil, nil, err
	}
	seed, err := hkdf.Key(sha256.New, token, nil, "echofog/link2/card-auth", 32)
	if err != nil {
		return nil, nil, err
	}
	signer, err = keys.NewEd25519Signer(seed)
	return queue, signer, err
}

func (r *Runtime) linkCards(name string) (store.KV, []linkCardQueue, error) {
	if r.cfg.Store == nil {
		return nil, nil, ErrNoCard
	}
	kv := r.cfg.Store.Store(linkCardNS)
	var all []linkCardQueue
	raw, err := kv.Get([]byte(name))
	switch {
	case err == nil:
		if err := json.Unmarshal(raw, &all); err != nil {
			return nil, nil, err
		}
	case !errors.Is(err, store.ErrNotFound):
		return nil, nil, err
	}
	return kv, all, nil
}

func saveLinkCards(kv store.KV, name string, all []linkCardQueue) error {
	raw, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return kv.Put([]byte(name), raw)
}

// PutLinkCard puts blob where the short form of the link named name finds it: on an anchor of this
// node that is in the signed list, whose card the readers of the same list hold. With no such anchor
// there is no short form: a reader could not find another one without the DHT. The same blob put
// lately is not sent again.
func (r *Runtime) PutLinkCard(ctx context.Context, name string, blob []byte) (anchor [32]byte, token [16]byte, err error) {
	recv := r.mailReceiver()
	if recv == nil {
		return anchor, token, ErrNoCard
	}
	r.card.linkMu.Lock()
	defer r.card.linkMu.Unlock()
	kv, all, err := r.linkCards(name)
	if err != nil {
		return anchor, token, err
	}
	now := r.clock.Now()
	all = r.sweepLinkCards(ctx, all, now)
	sum := sha256.Sum256(blob)
	err = ErrNoCard
	for _, device := range recv.Anchors() {
		card := r.cardBook.Latest(device)
		if card == nil || !r.listedAnchor(card.NodeID) {
			continue
		}
		i := slices.IndexFunc(all, func(q linkCardQueue) bool {
			return !q.Revoked && [32]byte(q.Relay) == device && now.Sub(time.Unix(q.Made, 0)) < linkCardRoll
		})
		q := linkCardQueue{Token: make([]byte, 16), Relay: device[:], Made: now.Unix()}
		if i >= 0 {
			q = all[i]
		} else if _, err = io.ReadFull(rand.Reader, q.Token); err != nil {
			return anchor, token, err
		}
		if i < 0 || string(q.Sum) != string(sum[:]) || now.Sub(time.Unix(q.Put, 0)) >= linkCardAgain {
			if err = r.depositLinkCard(ctx, device, q.Token, blob); err != nil {
				continue
			}
			q.Sum, q.Put = sum[:], now.Unix()
			if i >= 0 {
				all[i] = q
			} else {
				all = append(all, q)
			}
			if err = saveLinkCards(kv, name, all); err != nil {
				return anchor, token, err
			}
		}
		return card.NodeID, [16]byte(q.Token), nil
	}
	return anchor, token, err
}

// DropLinkCard empties the queues of the link named name: its short forms open no more. An anchor
// that does not answer is emptied at a later put.
func (r *Runtime) DropLinkCard(ctx context.Context, name string) error {
	r.card.linkMu.Lock()
	defer r.card.linkMu.Unlock()
	kv, all, err := r.linkCards(name)
	if err != nil || len(all) == 0 {
		if errors.Is(err, ErrNoCard) {
			return nil
		}
		return err
	}
	for i := range all {
		all[i].Revoked = true
	}
	return saveLinkCards(kv, name, r.sweepLinkCards(ctx, all, r.clock.Now()))
}

// sweepLinkCards forgets the queues that ended and empties the revoked ones.
func (r *Runtime) sweepLinkCards(ctx context.Context, all []linkCardQueue, now time.Time) []linkCardQueue {
	return slices.DeleteFunc(all, func(q linkCardQueue) bool {
		if now.Sub(time.Unix(q.Made, 0)) >= linkCardDays*24*time.Hour || len(q.Token) != 16 || len(q.Relay) != 32 {
			return true
		}
		return q.Revoked && r.emptyLinkCard(ctx, [32]byte(q.Relay), q.Token) == nil
	})
}

func (r *Runtime) depositLinkCard(ctx context.Context, device [32]byte, token, blob []byte) error {
	queue, signer, err := linkCardKeys(token)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, linkCardTimeout)
	defer cancel()
	conn, err := r.ownAnchorDialer().Dial(ctx, device)
	if err != nil {
		return err
	}
	defer conn.Close()
	// a queue made before is refused here and takes the deposit below
	_, createErr := conn.CreateQueue(ctx, mailbox.QueueCreate{Req: 1, Queue: queue, AuthKey: signer.Public().Key(), TTL: linkCardDays, Kept: true})
	got, err := conn.Deposit(ctx, mailbox.Deposit{Req: 2, Queue: queue, Blob: blob})
	if err != nil {
		return errors.Join(createErr, err)
	}
	if got.Status != mailbox.StatusStored {
		return errors.Join(createErr, fmt.Errorf("node: the anchor did not take the card of a link: status %d", got.Status))
	}
	return nil
}

func (r *Runtime) emptyLinkCard(ctx context.Context, device [32]byte, token []byte) error {
	ctx, cancel := context.WithTimeout(ctx, linkCardTimeout)
	defer cancel()
	conn, err := r.ownAnchorDialer().Dial(ctx, device)
	if err != nil {
		return err
	}
	defer conn.Close()
	queue, signer, err := linkCardKeys(token)
	if err != nil {
		return err
	}
	for req := uint64(1); req < 64; req += 2 {
		items, err := fetchLinkCard(ctx, conn, queue, signer, req, nil)
		if errors.Is(err, ErrNoLinkCard) || err == nil && len(items.Items) == 0 {
			return nil
		}
		if err != nil {
			return err
		}
		ack := mailbox.Ack{Req: req + 1, Queue: queue}
		for _, it := range items.Items {
			ack.IDs = append(ack.IDs, it.ID)
		}
		ack.Auth = signer.Sign(mailbox.AuthInput(mailbox.OpAck, conn.SID(), queue, ack.Req))
		if err := conn.Ack(ctx, ack); err != nil {
			return err
		}
	}
	return errors.New("node: the card of a link is not emptied")
}

func fetchLinkCard(ctx context.Context, conn mailbox.Conn, queue []byte, signer *keys.Signer, req uint64, after []byte) (mailbox.Items, error) {
	items, err := conn.Fetch(ctx, mailbox.Fetch{Req: req, Queue: queue, After: after, Max: 16,
		Auth: signer.Sign(mailbox.AuthInput(mailbox.OpFetch, conn.SID(), queue, req))})
	var remote *mailbox.RemoteError
	if errors.As(err, &remote) && remote.Code == uint32(frame.CodeRefused) {
		return items, ErrNoLinkCard // there is no such queue
	}
	return items, err
}

// GetLinkCard fetches from the anchor of node ID anchor what a short link points at. The anchor is
// asked through a relay only and under an identity made for this one fetch: it learns nothing of who
// opened the link. The queue is opened by the key of the token.
func (r *Runtime) GetLinkCard(ctx context.Context, anchor [32]byte, token [16]byte, sum [8]byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*linkCardTimeout)
	defer cancel()
	card, err := r.anchorByNode(ctx, anchor)
	if err != nil {
		return nil, err
	}
	queue, signer, err := linkCardKeys(token[:])
	if err != nil {
		return nil, err
	}
	conn, err := r.linkCardConn(ctx, card)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var after []byte
	for req := uint64(1); req < 64; req++ {
		items, err := fetchLinkCard(ctx, conn, queue, signer, req, after)
		if err != nil {
			return nil, err
		}
		for _, it := range items.Items {
			if got := sha256.Sum256(it.Blob); [8]byte(got[:8]) == sum {
				return it.Blob, nil
			}
		}
		if !items.More || len(items.Items) == 0 {
			break
		}
		after = items.Items[len(items.Items)-1].ID
	}
	return nil, ErrNoLinkCard
}

// throwawayConn is a mailbox stream of a session made for it: both end with it.
type throwawayConn struct {
	mailbox.Conn
	end func()
}

func (c throwawayConn) Close() error {
	err := c.Conn.Close()
	c.end()
	return err
}

func (r *Runtime) linkCardConn(ctx context.Context, card *objects.Card) (mailbox.Conn, error) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		return nil, fmt.Errorf("node: throwaway identity: %w", err)
	}
	local, err := r.throwawayLocal(ctx, tw)
	if err != nil {
		tw.Destroy()
		return nil, err
	}
	// the card of the anchor is known: the handshake is keyed by it, so the anchor is authenticated and
	// this node is not
	local.Suites = []uint16{handshake.SuiteXK}
	local.Services = slices.DeleteFunc(local.Services, func(o handshake.ServiceOffer) bool { return uint64(o.ID) != service.Mailbox })
	opt := r.clientDialOpt(card.DeviceID)
	opt.Card, opt.Local, opt.ViaRelay, opt.hidden = card, &local, true, true
	ctx, cancel := context.WithTimeout(ctx, linkCardTimeout)
	defer cancel()
	p, st, err := r.Open(ctx, DeviceID(card.DeviceID), service.Mailbox, opt)
	if err != nil {
		tw.Destroy()
		if r.CallRoute() == route.Relay {
			err = fmt.Errorf("%w: %w", ErrRelayRequired, err)
		}
		return nil, err
	}
	return throwawayConn{mailbox.NewStreamConn(st, p.SID, nil), func() {
		if est := r.sessionBySID(p.SID); est != nil && est.Session != nil {
			_ = est.Session.Close()
		}
		tw.Destroy()
	}}, nil
}

// anchorByNode is the public card of the anchor of a node ID that the signed anchor list names: one held,
// else one the DHT has. A link that points anywhere else is not followed.
func (r *Runtime) anchorByNode(ctx context.Context, node [32]byte) (*objects.Card, error) {
	if !r.listedAnchor(node) {
		return nil, unknownAnchor(node)
	}
	held := func() *objects.Card {
		for _, c := range r.cardBook.LatestCards(0) {
			if c.NodeID == node && c.Scope == objects.ScopePublic {
				return c
			}
		}
		return nil
	}
	if c := held(); c != nil {
		return c, nil
	}
	found, err := r.lookupAnchor(ctx, node)
	if err != nil {
		return nil, err
	}
	for _, c := range found {
		if c != nil && c.NodeID == node && c.Scope == objects.ScopePublic && r.IngestPeerCard(c.Env.Raw) == nil {
			return c, nil
		}
	}
	return nil, unknownAnchor(node)
}
