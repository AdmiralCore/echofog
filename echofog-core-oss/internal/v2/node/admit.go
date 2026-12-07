package node

// The admission queue of a group (group-invite.md section 1.4): a public link queue of its own, whose
// introduction lies on a mail anchor as the full link of a short link does (objects.md §10.4). Who writes
// into it does so under an identity made for the one deposit.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	// admitPrefix starts the name of an admission queue.
	admitPrefix = "admit:"
	admitNS     = "v2/node/admit"
	// admitQueueLife is how long the queue lasts before it is made again.
	admitQueueLife = 30 * 24 * time.Hour
	// admitCardLife is how long the introduction put is kept as it is: a new one is a new record in the
	// log of the group.
	admitCardLife = 72 * time.Hour
	// admitToKey keeps, for a queue this node writes into, the anchor it lies on.
	admitToKey = "to/"
)

// errBadAdmit is a pointer that leads to no admission queue.
var errBadAdmit = errors.New("node: not an admission queue")

type admitRec struct {
	Intro []byte `json:"i"`
	Made  int64  `json:"m"`
}

func admitName(group string) string {
	h := sha256.Sum256([]byte(group))
	return admitPrefix + hex.EncodeToString(h[:16])
}

// AdmitPointer opens the admission queue of a group and puts its introduction on an anchor of the
// signed list: the pointer for the record of this node in the group.
func (r *Runtime) AdmitPointer(ctx context.Context, group string) (anchor [32]byte, token [16]byte, sum [8]byte, err error) {
	if r.cfg.Store == nil {
		return anchor, token, sum, ErrNoCard
	}
	name := admitName(group)
	now := r.clock.Now()
	blob, err := r.LinkIntro(name, now.Add(admitQueueLife), true)
	if err != nil {
		return anchor, token, sum, err
	}
	var in chatpb.LinkIntro
	if err := proto.Unmarshal(blob, &in); err != nil {
		return anchor, token, sum, err
	}
	// a newcomer goes to anchors of the signed list only, and the queue lies on every anchor of this node
	listed := slices.DeleteFunc(slices.Clone(r.MailAnchors()), func(a objects.Anchor) bool { return !r.listedAnchor(a.Node) })
	q := r.queueRef(mailbox.RoleLink, name, listed)
	if q == nil {
		return anchor, token, sum, ErrNoCard
	}
	in.Queue = q
	if blob, err = proto.Marshal(&in); err != nil {
		return anchor, token, sum, err
	}
	kv := r.cfg.Store.Store(admitNS)
	var kept admitRec
	var old chatpb.LinkIntro
	if raw, err := kv.Get([]byte(name)); err == nil && json.Unmarshal(raw, &kept) == nil &&
		now.Sub(time.Unix(kept.Made, 0)) < admitCardLife && proto.Unmarshal(kept.Intro, &old) == nil && proto.Equal(old.GetQueue(), in.GetQueue()) {
		blob = kept.Intro
	} else {
		raw, err := json.Marshal(admitRec{Intro: blob, Made: now.Unix()})
		if err != nil {
			return anchor, token, sum, err
		}
		if err := kv.Put([]byte(name), raw); err != nil {
			return anchor, token, sum, err
		}
	}
	anchor, token, err = r.PutLinkCard(ctx, name, blob)
	h := sha256.Sum256(blob)
	copy(sum[:], h[:])
	return anchor, token, sum, err
}

// CloseAdmit ends the admission queue of a group: nothing is read from it any more.
func (r *Runtime) CloseAdmit(ctx context.Context, group string) error {
	if r.cfg.Store == nil {
		return nil
	}
	name := admitName(group)
	return errors.Join(r.CloseLinkQueue(name), r.DropLinkCard(ctx, name), r.cfg.Store.Store(admitNS).Delete([]byte(name)))
}

// OfferAdmit fetches the introduction a pointer names and takes it as that of a link this node opens.
// Only anchors of the signed list are gone to, and none of them learns who asks.
func (r *Runtime) OfferAdmit(ctx context.Context, account, anchor [32]byte, token [16]byte, sum [8]byte) error {
	if r.cfg.Store == nil {
		return ErrNoCard
	}
	blob, err := r.GetLinkCard(ctx, anchor, token, sum)
	if err != nil {
		return err
	}
	in, err := chatpb.ParseLinkIntro(blob)
	if err != nil {
		return err
	}
	q := in.GetQueue()
	if len(q.GetAnchor()) != 32 || len(q.GetQueue()) != mailbox.QueueSize {
		return errBadAdmit
	}
	if _, err := r.anchorByNode(ctx, [32]byte(q.GetAnchor())); err != nil {
		return err
	}
	// marked before the introduction is taken: taking it sends what waits
	kv, key := r.cfg.Store.Store(admitNS), []byte(admitToKey+string(q.GetQueue()))
	if err := kv.Put(key, q.GetAnchor()); err != nil {
		return err
	}
	if err := r.OfferLink(account, in); err != nil {
		return errors.Join(err, kv.Delete(key))
	}
	return nil
}

// admitQueue says whether this node writes into queue as into an admission queue.
func (r *Runtime) admitQueue(queue []byte) bool {
	if r.cfg.Store == nil {
		return false
	}
	at, err := r.cfg.Store.Store(admitNS).Get([]byte(admitToKey + string(queue)))
	return err == nil && len(at) == 32
}

// depositUnnamed takes the deposits into an admission queue: through a relay, to an anchor of the signed
// list, under an identity made for this one (chat.MailboxMail.Unnamed).
func (r *Runtime) depositUnnamed(ctx context.Context, t chat.MailTarget, envelope []byte) (uint32, bool, error) {
	if r.cfg.Store == nil {
		return 0, false, nil
	}
	at, err := r.cfg.Store.Store(admitNS).Get([]byte(admitToKey + string(t.Queue[:])))
	if err != nil || len(at) != 32 {
		return 0, false, nil
	}
	card, err := r.anchorByNode(ctx, [32]byte(at))
	if err != nil {
		return 0, true, err
	}
	conn, err := r.linkCardConn(ctx, card)
	if err != nil {
		return 0, true, err
	}
	defer conn.Close()
	st, err := mailbox.DepositProved(ctx, conn, t.Queue[:], envelope)
	return st, true, err
}
