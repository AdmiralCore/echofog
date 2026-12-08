package objects

import (
	"bytes"
	"compress/flate"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Links v2 (objects.md §10):
//
//	echofog://join?v=2&card=<card64>[&s=<secret64>]
//	card64 = base64url-nopad(method(u8) ‖ data), method 0: the envelope, 1: raw DEFLATE of it

const (
	// DefaultJoinPage is the join page the https form of a link points at: the host and the path of
	// the page published from site/join in this repository. A fork with its own page sets its own.
	DefaultJoinPage = "admiralcore.github.io/echofog"

	linkPrefix = "echofog://join?"
	webMarker  = "/join/#join?"
	// The slash forms are what v1 links looked like in chats (join/?): the decoder takes them, the
	// encoder never writes them.
	linkPrefixSlash = "echofog://join/?"
	webMarkerSlash  = "/join/#join/?"
	// maxLink bounds the whole link before it is split: the card parameter alone is bounded by
	// maxCard64, but unknown parameters are ignored and must not cost unbounded work.
	maxLink       = 48 << 10
	maxEntryLine  = 512
	maxCardEnv    = MaxCardEnvelope
	accessSecretN = 16
	// maxCard64 bounds the card parameter before decoding (a DEFLATE stream of the largest card
	// is at most a few bytes longer than the card).
	maxCard64 = 20480
	// ExitEpochLen is the length of an exit access generation: in a link (§10.1) and in the
	// `epoch` field of TCP_CONNECT/UDP_OPEN (services.md §7). One value for the whole system, so
	// the encoder and the parsers cannot drift apart.
	ExitEpochLen = 16

	LinkMethodRaw     = 0x00
	LinkMethodDeflate = 0x01

	passIDLabel = "echofog/hs2/pass-id"
)

var (
	// ErrOtherVersion is the refusal of a link with v ≠ 2 ("made by another version").
	ErrOtherVersion = errors.New("objects: link made by another version")
	// ErrBadLink reports a link that cannot be parsed.
	ErrBadLink = errors.New("objects: bad link")
)

var b64 = base64.RawURLEncoding.Strict()

// Link is a parsed v2 link. Card is the card envelope exactly as carried.
type Link struct {
	Card   []byte
	Secret []byte // 16-byte access secret of an invitation link, nil for a contact link
	// Epoch is the exit access generation of the link: 16 opaque bytes, nil when the link carries
	// none (generation 0, objects.md §10.1). It is a bearer value, not part of the card: a card is
	// public, so a new generation in it would be readable by the holder of an old link.
	Epoch []byte
	// Intro is the parameter i as carried (decoded), nil when the link has none: the keys and the
	// link queue of its owner (chat/pb ParseLinkIntro).
	Intro  []byte
	Method byte
	// Node is the unsigned entry line n= of the link (bootstrap-list.md section 5), empty when the
	// link has none or a bad one.
	Node string
}

func badLink(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadLink, fmt.Sprintf(format, args...))
}

// EncodeLink builds a link for a card envelope, with the shorter of the two methods (raw on a tie).
// secret is nil for a contact link.
func EncodeLink(card, secret []byte) (string, error) {
	return encodeLink(card, secret, nil)
}

// EncodeLinkEpoch builds a link that also carries an exit access generation: 16 opaque bytes, or
// nil for none (objects.md §10.1).
func EncodeLinkEpoch(card, secret, epoch []byte) (string, error) {
	if len(epoch) != 0 && len(epoch) != ExitEpochLen {
		return "", badLink("access generation of %d bytes", len(epoch))
	}
	return encodeLink(card, secret, epoch)
}

func encodeLink(card, secret, epoch []byte) (string, error) {
	if len(card) == 0 || len(card) > maxCardEnv {
		return "", badLink("card of %d bytes", len(card))
	}
	if secret != nil && len(secret) != accessSecretN {
		return "", badLink("secret of %d bytes", len(secret))
	}
	var z bytes.Buffer
	w, err := flate.NewWriter(&z, flate.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(card); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	data := append([]byte{LinkMethodRaw}, card...)
	if z.Len()+1 < len(data) {
		data = append([]byte{LinkMethodDeflate}, z.Bytes()...)
	}
	s := linkPrefix + "v=2&card=" + b64.EncodeToString(data)
	if secret != nil {
		s += "&s=" + b64.EncodeToString(secret)
	}
	if len(epoch) != 0 {
		s += "&e=" + b64.EncodeToString(epoch)
	}
	return s, nil
}

// MaxLinkIntro bounds the decoded parameter i of a link.
const MaxLinkIntro = 16384

// EncodeLinkIntro builds a link that also carries an intro (objects.md §10.1).
func EncodeLinkIntro(card, secret, epoch, intro []byte) (string, error) {
	if len(intro) == 0 || len(intro) > MaxLinkIntro {
		return "", badLink("intro of %d bytes", len(intro))
	}
	s, err := EncodeLinkEpoch(card, secret, epoch)
	if err != nil {
		return "", err
	}
	if s += "&i=" + b64.EncodeToString(intro); len(s) > maxLink {
		return "", badLink("link of %d bytes", len(s))
	}
	return s, nil
}

// WebLink returns the web form of a link: https://<join host>/join/#<link without echofog://>.
func WebLink(joinHost, link string) string {
	return "https://" + joinHost + "/join/#" + strings.TrimPrefix(link, "echofog://")
}

// JoinPageOK reports whether the text names a join page: a host, with the path of the page if it has
// one (DefaultJoinPage); no scheme, query, user part or fragment, and it does not start with "/".
func JoinPageOK(page string) bool {
	return page != "" && !strings.HasPrefix(page, "/") && !strings.Contains(page, "://") && !strings.ContainsAny(page, "?#@\\ ")
}

// JoinPageOf is the join page of a profile: the one it chose, if it names a page, else the built-in
// one (SPACE-WEBLINK-3). The https form of a space invitation is made on it.
func JoinPageOf(chosen string) string {
	if JoinPageOK(chosen) {
		return chosen
	}
	return DefaultJoinPage
}

// WebForm returns the https form of a link: web when the core has a page host of its own, the
// built-in join page otherwise, so the link stays tappable in messengers (EXIT-SHARE-1 H1). Every
// place that hands out the link builds it here, so the card and the copy never differ.
func WebForm(web, link string) string {
	if web != "" {
		return web
	}
	if link == "" {
		return ""
	}
	return WebLink(DefaultJoinPage, link)
}

// linkQuery is the parameters of a link or its web form.
func linkQuery(s string) (string, error) {
	var q string
	switch {
	case strings.HasPrefix(s, linkPrefix):
		q = s[len(linkPrefix):]
	case strings.HasPrefix(s, linkPrefixSlash):
		q = s[len(linkPrefixSlash):]
	case strings.HasPrefix(s, "https://"):
		rest := s[len("https://"):]
		marker := webMarker
		i := strings.Index(rest, marker)
		if j := strings.Index(rest, webMarkerSlash); j > 0 && (i < 0 || j < i) {
			marker, i = webMarkerSlash, j
		}
		// The page may sit under a path (the published page is .../echofog/join/), but never under
		// userinfo, a query or a fragment, which would make the page ambiguous.
		if i <= 0 || strings.ContainsAny(rest[:i], "?#@\\ \t\r\n") {
			return "", badLink("not a join page")
		}
		q = rest[i+len(marker):]
	default:
		return "", badLink("not an echofog://join link")
	}
	return q, nil
}

// ParseLink parses a link or its web form. It decodes the card but does not verify it (see
// Link.Verify). Unknown parameters are ignored; the known ones must appear in the order v, card,
// s, e, i, each at most once.
func ParseLink(s string) (*Link, error) {
	if len(s) > maxLink {
		return nil, badLink("link of %d bytes", len(s))
	}
	q, err := linkQuery(s)
	if err != nil {
		return nil, err
	}
	var v, card, secret, epoch, intro, node string
	var seenV, seenCard, seenS, seenE, seenI bool
	nodes := 0
	order := 0
	for _, kv := range strings.Split(q, "&") {
		k, val, _ := strings.Cut(kv, "=")
		var rank int
		switch k {
		case "v":
			if seenV {
				return nil, badLink("v twice")
			}
			v, seenV, rank = val, true, 1
		case "card":
			if seenCard {
				return nil, badLink("card twice")
			}
			card, seenCard, rank = val, true, 2
		case "s":
			if seenS {
				return nil, badLink("s twice")
			}
			secret, seenS, rank = val, true, 3
		case "e":
			if seenE {
				return nil, badLink("e twice")
			}
			epoch, seenE, rank = val, true, 4
		case "i":
			if seenI {
				return nil, badLink("i twice")
			}
			intro, seenI, rank = val, true, 5
		case "n":
			// unsigned and optional: a bad one is dropped below, it never refuses the link
			node, nodes = val, nodes+1
			continue
		default:
			continue
		}
		if rank < order {
			return nil, badLink("parameters out of order")
		}
		order = rank
	}
	if !seenV {
		return nil, badLink("no version")
	}
	if v != "2" {
		return nil, ErrOtherVersion
	}
	if !seenCard || card == "" || len(card) > maxCard64 {
		return nil, badLink("card parameter")
	}
	raw, err := b64.DecodeString(card)
	if err != nil || len(raw) < 2 {
		return nil, badLink("card encoding")
	}
	l := &Link{Method: raw[0]}
	switch raw[0] {
	case LinkMethodRaw:
		l.Card = raw[1:]
	case LinkMethodDeflate:
		r := flate.NewReader(bytes.NewReader(raw[1:]))
		out, err := io.ReadAll(io.LimitReader(r, maxCardEnv+1))
		_ = r.Close()
		if err != nil {
			return nil, badLink("inflate: %v", err)
		}
		l.Card = out
	default:
		return nil, badLink("card method 0x%02x", raw[0])
	}
	if len(l.Card) == 0 || len(l.Card) > maxCardEnv {
		return nil, badLink("card of %d bytes", len(l.Card))
	}
	if seenS {
		sec, err := b64.DecodeString(secret)
		if err != nil || len(sec) != accessSecretN {
			return nil, badLink("access secret")
		}
		l.Secret = sec
	}
	if seenE {
		gen, err := b64.DecodeString(epoch)
		if err != nil || len(gen) != ExitEpochLen {
			return nil, badLink("access generation")
		}
		l.Epoch = gen
	}
	if seenI {
		in, err := b64.DecodeString(intro)
		if err != nil || len(in) == 0 || len(in) > MaxLinkIntro {
			return nil, badLink("intro")
		}
		l.Intro = in
	}
	if nodes == 1 {
		l.Node = entryLine(node)
	}
	return l, nil
}

// entryLine decodes the n= parameter; anything but one short line of printable ASCII is dropped.
func entryLine(v string) string {
	if len(v) > b64.EncodedLen(maxEntryLine) {
		return ""
	}
	raw, err := b64.DecodeString(v)
	if err != nil || len(raw) > maxEntryLine {
		return ""
	}
	for _, c := range raw {
		if c <= 0x20 || c > 0x7e {
			return ""
		}
	}
	return string(raw)
}

// WithEntryNode appends the entry line n= to a link, as the last parameter (bootstrap-list.md
// section 5). An empty or unfit line leaves the link as it is.
func WithEntryNode(link, line string) string {
	if line == "" {
		return link
	}
	v := b64.EncodeToString([]byte(line))
	if entryLine(v) != line || len(link)+len(v)+3 > maxLink {
		return link
	}
	return link + "&n=" + v
}

// Verify verifies the link's card. A link with an access secret must carry an invitation card whose
// invite_id is the secret's pass_id; a link without one must carry a public card.
func (l *Link) Verify(now time.Time) (*Card, error) {
	c, err := VerifyCard(l.Card, now)
	if err != nil {
		return nil, err
	}
	if l.Secret != nil {
		pid := PassID(l.Secret)
		if c.Scope != ScopeInvite || !bytes.Equal(c.Body.GetInviteId(), pid[:]) {
			return nil, invalid("invitation link: card is not the invitation's card")
		}
		return c, nil
	}
	if c.Scope != ScopePublic {
		return nil, invalid("contact link: card is not public")
	}
	return c, nil
}

// PassID returns the invitation pass selector HMAC-SHA256(S, "echofog/hs2/pass-id")[:8]
// (handshake.md §5): the invite_id of the invitation card.
func PassID(secret []byte) [8]byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(passIDLabel))
	var out [8]byte
	copy(out[:], m.Sum(nil))
	return out
}
