// Package links is the application layer of v2 links (objects.md §10): the node's contact link, the
// invitation links of a hidden node, the offline preview of a link and joining by it.
//
// The format and the card/link match rule live in objects (ParseLink, EncodeLink, Link.Verify);
// this package only decides what a node does with them. A link is untrusted input from a chat, a
// web page or a QR code: Open works offline, bounded, and never touches the network or the DHT.
package links

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// Errors for the UI; UserMessage turns them into Russian texts.
var (
	// ErrNotLink reports text that is not an EchoFog v2 link, or a link that cannot be parsed.
	ErrNotLink = errors.New("links: not an EchoFog link")
	// ErrOtherVersion reports a link whose v is not 2 ("made by another version").
	ErrOtherVersion = errors.New("links: link made by another version")
	// ErrMismatch reports a link and card that do not match (objects.md §10.1).
	ErrMismatch = errors.New("links: link and card do not match")
	// ErrExpired reports a link whose card has expired.
	ErrExpired = errors.New("links: link expired")
	// ErrRevoked reports an invitation the node itself refused: it answered the attempt and closed
	// it. The hidden node answers every refusal the same way (handshake.md §5), so a revoked,
	// expired and used-up invitation look the same from outside.
	ErrRevoked = errors.New("links: link revoked")
	// ErrUnreachable reports an invitation attempt that never got an answer: a closed UDP port, a
	// wrong address, a timeout. It is not a verdict about the invitation, and the UI must not call
	// it "revoked".
	ErrUnreachable = errors.New("links: the node did not answer")
	// ErrClock reports a card whose lifetime does not fit the device clock: a card issued for the
	// protocol maximum is seen by a device whose clock is behind as "lifetime too long". It is a
	// clock problem, not a damaged link, and the fix is to synchronise the clock.
	ErrClock = errors.New("links: card lifetime does not fit the device clock")
	// ErrNoContactLink reports a node without a public card (hidden, anonymous, or no cover).
	ErrNoContactLink = errors.New("links: node has no contact link")
	// ErrNoInviter reports Invite on a node without an access manager.
	ErrNoInviter = errors.New("links: node cannot mint invitations")
	// ErrNoDialer reports Redeem on a service without a dialer.
	ErrNoDialer = errors.New("links: no dialer")
	// ErrEntryNeedsConsent reports that the only way left is the entry node of the link, and a
	// relay-only route dials it only when the user agrees. Its text is a code for the window.
	ErrEntryNeedsConsent = errors.New("entry-needs-consent")
)

// Kind is the type of a link.
type Kind uint8

const (
	// KindContact is a link without an access secret: the public card of a node.
	KindContact Kind = iota + 1
	// KindInvitation is a link with an access secret: the invitation card of a hidden node.
	KindInvitation
)

func (k Kind) String() string {
	switch k {
	case KindContact:
		return "contact"
	case KindInvitation:
		return "invitation"
	default:
		return fmt.Sprintf("kind(%d)", uint8(k))
	}
}

// Preview is what a link shows before joining. It never carries the access secret.
type Preview struct {
	Kind   Kind
	Node   [32]byte
	Device [32]byte
	// NotAfter is when the card in the link expires.
	NotAfter time.Time
	// Card is the verified card.
	Card *objects.Card
	// Intro is the parameter i of the link, checked against the card; nil when the link has none.
	Intro *chatpb.LinkIntro
}

// Clock is the node's corrected clock (AD13).
type Clock interface{ Now() time.Time }

// CardSource gives the node's current card of a scope. *cards.CardBuilder satisfies it.
type CardSource interface {
	Current(ctx context.Context, scope objects.Scope) (*cards.IssuedCard, error)
}

// Inviter mints invitations. *access.Manager satisfies it.
type Inviter interface {
	Mint(ctx context.Context, opt access.MintOptions) (*access.Minted, error)
}

// Dialer opens a session to a device. *node.Runtime satisfies it.
type Dialer interface {
	Session(ctx context.Context, peer node.DeviceID, opt node.DialOpt) (node.Peer, *mux.Session, error)
}

// Config configures a Service. Every part but the clock is optional: a node that does not mint
// invitations has no Inviter, a preview-only service has no Dialer.
type Config struct {
	Cards   CardSource
	Inviter Inviter
	Dialer  Dialer
	// Intros gives the links their parameter i and takes that of a link opened; nil: neither.
	Intros Intros
	// LinkCards keeps the full link on a mail anchor, and a contact link is then the short one;
	// nil: links are long and short ones are not opened.
	LinkCards LinkCards
	// Clock is required.
	Clock Clock
	// JoinHost is the host of the join page for the web form of links ("" = no web form).
	JoinHost string
	// EntryLine gives the entry line a minted link carries as n=; nil or empty: none.
	EntryLine func() string
	// UseEntry takes the n= line of a link being redeemed, before the dial; nil: the line is ignored.
	UseEntry func(ctx context.Context, line string)
	// EntryNeedsConsent says that the user has not agreed to dial that line's node; nil: never.
	EntryNeedsConsent func(line string) bool
	// Log receives the class of a failed redemption (policy, no-answer, timeout, ...), never the
	// link, the card or an address. Nil keeps the log quiet.
	Log *slog.Logger
}

// Link is a contact link and its web form.
type Link struct {
	URL     string
	Web     string
	Expires time.Time
	// Full and FullWeb are the long form beside a short URL, for a reader that cannot reach the
	// anchor; empty when URL is the long one.
	Full    string
	FullWeb string
	// ShortPending: the link is the long one because the short one is not to be had yet.
	ShortPending bool
}

// Invitation is a freshly minted invitation link. Its URL is a bearer secret (security.md §13): it
// is shown to its owner once and never printed by String, %v, %+v, %#v or a logger.
type Invitation struct {
	PassID     access.PassID
	URL        string
	Web        string
	Expires    time.Time
	MaxEntries uint32
}

func (i Invitation) redacted() string {
	return fmt.Sprintf("links.Invitation{pass %s, expires %s, entries %d, link hidden}",
		i.PassID, i.Expires.UTC().Format(time.RFC3339), i.MaxEntries)
}

// String implements fmt.Stringer without the link.
func (i Invitation) String() string { return i.redacted() }

// GoString implements fmt.GoStringer without the link.
func (i Invitation) GoString() string { return i.redacted() }

// LogValue implements slog.LogValuer without the link.
func (i Invitation) LogValue() slog.Value { return slog.StringValue(i.redacted()) }

// Service is the link service of one node. It is safe for concurrent use.
type Service struct {
	cfg Config
}

// New creates a Service.
func New(cfg Config) (*Service, error) {
	if cfg.Clock == nil {
		return nil, errors.New("links: a clock is required")
	}
	if h := cfg.JoinHost; h != "" && (strings.ContainsAny(h, "/?#@\\ \t\r\n") || strings.Contains(h, "://")) {
		return nil, fmt.Errorf("links: join host %q", h)
	}
	return &Service{cfg: cfg}, nil
}

func (s *Service) withEntry(link string) string {
	if s.cfg.EntryLine == nil {
		return link
	}
	return objects.WithEntryNode(link, s.cfg.EntryLine())
}

func (s *Service) web(link string) string {
	if s.cfg.JoinHost == "" {
		return ""
	}
	return objects.WebLink(s.cfg.JoinHost, link)
}

// ContactLink returns the link of the node's current public card (objects.md §10.2).
func (s *Service) ContactLink(ctx context.Context) (*Link, error) {
	return s.ContactLinkEpoch(ctx, nil)
}

// ContactLinkEpoch returns the contact link with an exit access generation (objects.md §10.1): the
// generation is part of the link, not of the card, and nil means none. The exit of a desktop hands
// out such links and rotates the generation when the owner revokes the old one.
func (s *Service) ContactLinkEpoch(ctx context.Context, epoch []byte) (*Link, error) {
	if s.cfg.Cards == nil {
		return nil, ErrNoContactLink
	}
	ic, err := s.cfg.Cards.Current(ctx, objects.ScopePublic)
	if err != nil {
		if errors.Is(err, cards.ErrNoPublicCard) {
			return nil, fmt.Errorf("%w: %v", ErrNoContactLink, err)
		}
		return nil, err
	}
	url, err := objects.EncodeLinkEpoch(ic.Envelope, nil, epoch)
	if err != nil {
		return nil, err
	}
	if epoch == nil {
		url = s.withIntro(url, ic.Envelope, nil, ContactQueue, s.cfg.Clock.Now().Add(contactQueueLife), true)
	}
	url = s.withEntry(url)
	l := &Link{URL: url, Web: s.web(url), Expires: time.Unix(int64(ic.NotAfter), 0)}
	if epoch == nil {
		s.Shorten(ctx, ContactQueue, l)
	}
	return l, nil
}

// Invite mints an invitation of a hidden node and returns its link (objects.md §10.3). The secret
// leaves the access manager only inside the link.
func (s *Service) Invite(ctx context.Context, opt access.MintOptions) (*Invitation, error) {
	if s.cfg.Inviter == nil {
		return nil, ErrNoInviter
	}
	m, err := s.cfg.Inviter.Mint(ctx, opt)
	if err != nil {
		return nil, err
	}
	url := m.Link
	if m.MaxEntries == 1 && len(m.Card) > 0 { // the personal link of one person
		url = s.withIntro(url, m.Card, m.Secret, PassQueue(m.PassID), m.LinkExpires, false)
	}
	for i := range m.Secret {
		m.Secret[i] = 0
	}
	url = s.withEntry(url)
	return &Invitation{PassID: m.PassID, URL: url, Web: s.web(url), Expires: m.LinkExpires, MaxEntries: m.MaxEntries}, nil
}

// Open parses and verifies a link offline at the service clock.
func (s *Service) Open(link string) (*Preview, error) { return Open(link, s.cfg.Clock.Now()) }

// Open parses and verifies a link offline at now: no network, no DHT (objects.md §10.1: the link is
// complete). Surrounding white space is ignored, and so is the white space a terminal puts inside a
// link it wrapped; the v1 slash form is accepted.
func Open(link string, now time.Time) (*Preview, error) {
	p, _, err := open(link, now)
	return p, err
}

// maxWrappedLink bounds the text joinWrapped takes: a terminal can put a break after every
// character, so a link wrapped with a one-byte break (LF, or CR alone) comes back at most twice its
// own length; a CRLF break would give three times. A real link is far shorter than this bound (an
// invitation is about 1.4 KiB), and a longer text is left as it is.
const maxWrappedLink = 2 * (16 << 10)

// linkSpace is the white space a terminal inserts when it wraps a long line.
var linkSpace = strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "")

// IsJoinForm reports whether s begins with a link that may carry the line breaks of a terminal:
// the echofog:// forms or the https join page. The slash web form of the page (…/join/#join/?…)
// is not one of them: only the three forms above are joined, so with the breaks of a terminal it
// does not open.
func IsJoinForm(s string) bool {
	return strings.HasPrefix(s, "echofog://join?") ||
		strings.HasPrefix(s, "echofog://join/?") ||
		(strings.HasPrefix(s, "https://") && strings.Contains(s, "/join/#join?"))
}

// joinWrapped removes the white space a terminal puts into a long line: a link copied from a
// terminal comes with line breaks or spaces inside it. Only a text that begins with a join link is
// touched; other text is left as it is. ParseLink still bounds the result.
func joinWrapped(s string) string {
	if len(s) > maxWrappedLink || !IsJoinForm(s) {
		return s
	}
	return linkSpace.Replace(s)
}

func open(text string, now time.Time) (*Preview, *objects.Link, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil, fmt.Errorf("%w: empty", ErrNotLink)
	}
	text = joinWrapped(text)
	l, err := objects.ParseLink(text)
	switch {
	case errors.Is(err, objects.ErrOtherVersion):
		return nil, nil, ErrOtherVersion
	case err != nil:
		return nil, nil, fmt.Errorf("%w: %v", ErrNotLink, err)
	}
	c, err := l.Verify(now)
	if err != nil {
		// Tell a card that is expired, a card that is damaged by itself, and a good card carried
		// by the wrong kind of link apart.
		_, cerr := objects.VerifyCard(l.Card, now)
		switch {
		case cerr == nil:
			return nil, nil, fmt.Errorf("%w: %v", ErrMismatch, err)
		case errors.Is(cerr, objects.ErrLifetime):
			return nil, nil, fmt.Errorf("%w: %v", ErrClock, cerr)
		case errors.Is(cerr, objects.ErrExpired):
			return nil, nil, ErrExpired
		default:
			return nil, nil, fmt.Errorf("%w: card: %v", ErrMismatch, cerr)
		}
	}
	kind := KindContact
	if l.Secret != nil {
		kind = KindInvitation
	}
	var intro *chatpb.LinkIntro
	if l.Intro != nil {
		if intro, err = checkIntro(l.Intro, c, now); err != nil {
			return nil, nil, err
		}
	}
	return &Preview{
		Kind: kind, Node: c.NodeID, Device: c.DeviceID,
		NotAfter: time.Unix(int64(c.Env.NotAfter), 0), Card: c, Intro: intro,
	}, l, nil
}

// checkIntro checks the parameter i against the card of its link (objects.md §10.1): every object
// is of the account of the card, the prekeys are of its device, the queue lies on an anchor.
func checkIntro(raw []byte, c *objects.Card, now time.Time) (*chatpb.LinkIntro, error) {
	bad := func(what string, err error) (*chatpb.LinkIntro, error) {
		if errors.Is(err, objects.ErrExpired) {
			return nil, ErrExpired
		}
		return nil, fmt.Errorf("%w: %s of the link", ErrMismatch, what)
	}
	in, err := chatpb.ParseLinkIntro(raw)
	if err != nil {
		return bad("intro", err)
	}
	dl, err := objects.VerifyCarriedDeviceList(in.GetDevices(), now)
	if err != nil || dl.NodeID != c.NodeID {
		return bad("device list", err)
	}
	pk, err := objects.VerifyPrekeys(in.GetPrekeys(), now)
	if err != nil || pk.DeviceID != c.DeviceID || !pk.VouchedBy(dl) {
		return bad("prekeys", err)
	}
	an, err := objects.VerifyAnchors(in.GetAnchors(), now, 0)
	if err != nil || an.NodeID != c.NodeID {
		return bad("anchors", err)
	}
	q := in.GetQueue()
	if !slices.ContainsFunc(an.List, func(a objects.Anchor) bool { return bytes.Equal(a.Node[:], q.GetAnchor()) }) {
		return bad("queue", nil)
	}
	if !now.Before(time.Unix(int64(q.GetNotAfter()), 0)) {
		return nil, ErrExpired
	}
	return in, nil
}

// Redeem joins by a link: it opens the link, then starts a session to the device of its card, with
// the access secret for an invitation. The node that minted the invitation redeems it in the first
// complete session (access.Manager.Redeem); the joiner receives the personal pass and the peer card
// over that session.
func (s *Service) Redeem(ctx context.Context, link string) (node.Peer, error) {
	link, err := s.Expand(ctx, link)
	if err != nil {
		return node.Peer{}, err
	}
	pv, l, err := open(link, s.cfg.Clock.Now())
	if err != nil {
		return node.Peer{}, err
	}
	if s.cfg.Dialer == nil {
		return node.Peer{}, ErrNoDialer
	}
	if l.Node != "" && s.cfg.UseEntry != nil {
		// before the dial: the entry node may be the only way to the owner of the link
		s.cfg.UseEntry(ctx, l.Node)
	}
	secret := l.Secret
	defer func() {
		for i := range secret {
			secret[i] = 0
		}
	}()
	device := node.DeviceID(pv.Device)
	peer, _, err := s.cfg.Dialer.Session(ctx, device, node.DialOpt{Card: pv.Card, AccessSecret: secret, Explicit: true})
	if err != nil && l.Node != "" && errors.Is(err, node.ErrRelayRequired) &&
		s.cfg.EntryNeedsConsent != nil && s.cfg.EntryNeedsConsent(l.Node) {
		// no way of our own, and the node of the link waits for the user's word
		return node.Peer{}, ErrEntryNeedsConsent
	}
	if err != nil {
		// The link names the device and the listener: the user asked for this carrier, so the
		// country policy must not cut it (V2-FIELD-1).
		s.logFailure(pv.Kind, err)
		// A timeout is the shape a closed UDP port takes: no answer arrived, so it is the
		// transport talking, not the invitation. A cancellation is the caller's own decision and
		// stays as it is.
		if errors.Is(err, context.DeadlineExceeded) {
			return node.Peer{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return node.Peer{}, err
		}
		// A refusal of the route policy is a clear answer, not a silent close: it must not read as
		// "revoked".
		if errors.Is(err, node.ErrNoDomesticEntry) || errors.Is(err, node.ErrRouteUnsupported) {
			return node.Peer{}, err
		}
		if pv.Kind == KindInvitation {
			// The node closed the handshake itself: the invitation was refused (revoked, used up,
			// expired). Anything else never reached a verdict — a closed port or a timeout must
			// not read as "revoked".
			if errors.Is(err, session.ErrSilent) {
				return node.Peer{}, fmt.Errorf("%w: %v", ErrRevoked, err)
			}
			return node.Peer{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
		}
		return node.Peer{}, err
	}
	if peer.Device != device || peer.Node != node.NodeID(pv.Node) {
		return node.Peer{}, errors.New("links: the session is not with the device of the link")
	}
	return peer, nil
}

// logFailure writes why a link opened or not, by class only: no link, card, device or address.
func (s *Service) logFailure(kind Kind, err error) {
	if s.cfg.Log == nil || err == nil {
		return
	}
	// INFO: the user opened this link and waits for an answer; a failure that stays on DEBUG leaves
	// the journal silent about why nothing was sent (LOCAL-INVITE-1b). Class only, like every refusal.
	s.cfg.Log.Info("links: a link could not be used", "kind", kind.String(), "class", node.DialFailureClass(err))
}

// UserMessage is the Russian text of an error for the UI, in a neutral form. It never repeats the
// internal error text.
func UserMessage(err error) string {
	switch {
	case errors.Is(err, ErrOtherVersion):
		return "Ссылка создана другой версией EchoFog"
	case errors.Is(err, ErrClock):
		return "Время на устройстве отличается от времени узла — синхронизируйте часы и повторите"
	case errors.Is(err, ErrUnreachable):
		return "Узел не отвечает: проверьте, что он включён и UDP-порт открыт в файрволе"
	case errors.Is(err, ErrRevoked):
		return "Ссылка отозвана или больше не действует"
	case errors.Is(err, ErrNoCardReach):
		return "Не удалось получить данные по короткой ссылке: узел, на котором они лежат, не отвечает. Можно попросить полную ссылку"
	case errors.Is(err, ErrNotLink):
		return "Это не ссылка EchoFog"
	case errors.Is(err, ErrMismatch):
		return "Ссылка повреждена: данные в ней не совпадают"
	case errors.Is(err, ErrExpired):
		return "Ссылка недействительна: истёк срок её действия"
	case errors.Is(err, ErrNoContactLink):
		return "У этого узла нет публичной ссылки"
	case errors.Is(err, ErrNoInviter):
		return "Этот узел не создаёт приглашения"
	default:
		return "Не удалось использовать ссылку"
	}
}
