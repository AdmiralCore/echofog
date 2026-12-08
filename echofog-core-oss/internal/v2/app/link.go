package app

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	dialplan "github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	maxLinkText = 48 << 10 // objects.maxLink: a longer link is never valid
	webMarker   = "/join/#join"
	trimTail    = ".,;:!?)]}>\"'»…"
)

// ExtractLink finds the first EchoFog link in pasted text (a chat message, a web page): the
// echofog:// form or the https join page. It returns the link without surrounding punctuation.
// Work is bounded by the text length: a white-space separated token longer than a link is skipped
// without being searched.
func ExtractLink(text string) (string, bool) {
	i := 0
	for i < len(text) {
		r, n := utf8.DecodeRuneInString(text[i:])
		if unicode.IsSpace(r) {
			i += n
			continue
		}
		j := i
		for j < len(text) {
			r, n := utf8.DecodeRuneInString(text[j:])
			if unicode.IsSpace(r) {
				break
			}
			j += n
		}
		if j-i <= maxLinkText+64 {
			if l, ok := linkInToken(text[i:j]); ok {
				return l, true
			}
		}
		i = j
	}
	return "", false
}

func linkInToken(tok string) (string, bool) {
	for off := 0; off < len(tok); off++ {
		rest := tok[off:]
		switch {
		case strings.HasPrefix(rest, "echofog://"):
		case strings.HasPrefix(rest, "https://") && strings.Contains(rest, webMarker):
		default:
			continue
		}
		rest = strings.TrimRight(rest, trimTail)
		if len(rest) > maxLinkText || rest == "echofog:" || rest == "echofog:/" || rest == "echofog://" {
			return "", false
		}
		return rest, true
	}
	return "", false
}

// LinkInfo is what a link shows before joining. It never carries the access secret.
type LinkInfo struct {
	Kind    string // "contact" | "invitation"
	Node    string
	Expires time.Time
	// Server says the card is of a server (a relay or exit), not of a person.
	Server bool
}

func (a *App) open(text string) (info LinkInfo, link string, node, device [32]byte, err error) {
	link, ok := ExtractLink(text)
	if !ok {
		return info, "", node, device, links.ErrNotLink
	}
	pv, err := a.cfg.Links.Open(link)
	if err != nil {
		// A link copied from a terminal can be wrapped across lines: the first token is then only
		// its beginning, and links.Open is the place that joins it back, touching a text only when
		// it begins with a join link. That second pass over the whole pasted text is the one that
		// reads a wrapped link, so its refusal (expired, damaged, another version, revoked) is the
		// answer; a text that merely has a link inside it keeps the refusal of the first token.
		if raw := strings.TrimSpace(text); raw != link {
			pv2, err2 := a.cfg.Links.Open(raw)
			switch {
			case err2 == nil:
				pv, link, err = pv2, raw, nil
			case links.IsJoinForm(raw):
				err = err2
			}
		}
	}
	if err != nil {
		return info, "", node, device, err
	}
	info = LinkInfo{Kind: pv.Kind.String(), Node: hex.EncodeToString(pv.Node[:]), Expires: pv.NotAfter,
		Server: pv.Card != nil && pv.Card.Role() == objects.RoleServer}
	return info, link, pv.Node, pv.Device, nil
}

// expand is text with a short link in it fetched to its full form (objects.md §10.4); any other
// text comes back as it is.
func (a *App) expand(ctx context.Context, text string) (string, error) {
	s, ok := a.cfg.Links.(linkShortener)
	link, found := ExtractLink(text)
	if !ok || !found {
		return text, nil
	}
	if _, short := links.PreviewShort(link); !short {
		return text, nil
	}
	return s.Expand(ctx, link)
}

// ExpandLink is text with a short link in it fetched to its full form; any other text comes back as it is.
func (a *App) ExpandLink(ctx context.Context, text string) (string, error) {
	return a.expand(ctx, text)
}

// Preview reads a link offline: nothing is dialed. A short link says only whose it is.
func (a *App) Preview(text string) (LinkInfo, error) {
	if link, ok := ExtractLink(text); ok {
		if pv, short := links.PreviewShort(link); short {
			return LinkInfo{Kind: pv.Kind.String(), Node: hex.EncodeToString(pv.Node[:])}, nil
		}
	}
	info, _, _, _, err := a.open(text)
	return info, err
}

// linkIntroducer is the optional part of Links that takes the intro of a link (objects.md §10.1).
type linkIntroducer interface{ Introduce(link string) error }

// AddByLink joins by a link and saves the contact. A link to this node, to a blocked contact or a
// link that does not open is refused before anything is dialed; the session that comes back must
// be with the node and the device of the link.
func (a *App) AddByLink(ctx context.Context, text string) (Contact, error) {
	text, err := a.expand(ctx, text)
	if err != nil {
		return Contact{}, err
	}
	info, link, node, device, err := a.open(text)
	if err != nil {
		return Contact{}, err
	}
	if node == a.cfg.Self {
		return Contact{}, ErrSelf
	}
	a.cmu.Lock()
	old, oerr := a.loadContact(info.Node)
	a.cmu.Unlock()
	if errors.Is(oerr, ErrBlocked) || oerr == nil && old.Blocked {
		return Contact{}, ErrBlocked
	}
	if oerr != nil {
		// a new contact needs room; asked before anything is dialed
		a.cmu.Lock()
		full, ferr := a.full()
		a.cmu.Unlock()
		if ferr != nil {
			return Contact{}, ferr
		}
		if full {
			return Contact{}, ErrTooManyContacts
		}
	}
	introduced := false
	if i, ok := a.cfg.Links.(linkIntroducer); ok {
		introduced = i.Introduce(link) == nil
	}
	peer, err := a.cfg.Links.Redeem(ctx, link)
	switch {
	case err != nil && introduced && (errors.Is(err, links.ErrUnreachable) || errors.Is(err, dialplan.ErrNeedRelay)):
		// the node is away, or only a relay could reach it just now: the contact is saved and written to
		// over the queue of its link
	case err != nil:
		return Contact{}, err
	case [32]byte(peer.Node) != node || [32]byte(peer.Device) != device:
		return Contact{}, errors.New("app: the session is not with the node of the link")
	}
	added := false
	defer func() { // runs once cmu is free
		if added {
			a.addedByHand(info.Node)
		}
	}()
	a.cmu.Lock()
	defer a.cmu.Unlock()
	rec, err := a.loadContact(info.Node)
	switch {
	case errors.Is(err, ErrNoContact):
		if full, ferr := a.full(); ferr != nil { // the list may have filled while we dialed
			return Contact{}, ferr
		} else if full {
			return Contact{}, ErrTooManyContacts
		}
		rec = contactRec{Alias: defaultAlias(info.Node), Added: a.cfg.Clock.Now().Unix()}
	case err != nil:
		return Contact{}, err
	case rec.Blocked:
		return Contact{}, ErrBlocked
	}
	rec.Device = hex.EncodeToString(device[:])
	if err := a.saveContact(info.Node, rec); err != nil {
		return Contact{}, err
	}
	added = true
	return rec.contact(info.Node), nil
}

// ReadOnlyDeviceText is the banner of a device that only reads while the account is open on another one (MULTIDEVICE-1).
const ReadOnlyDeviceText = "Этот аккаунт уже открыт на другом устройстве: здесь пока только чтение"
