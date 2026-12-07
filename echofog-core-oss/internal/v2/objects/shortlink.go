package objects

import (
	"errors"
	"strings"
)

// The short form of a link (objects.md §10.4):
//
//	echofog://join?v=2&k=<akey64>&p=<anchor64‖token64>&h=<sum64>[&s=<secret64>][&n=<entry64>]
//
// The card and the intro are not in it: they lie on a mail anchor of the owner and are fetched by
// the token.

// ErrNotShort reports a text that is not a short link: a long link, or no link at all.
var ErrNotShort = errors.New("objects: not a short link")

// ShortLink is a parsed short link.
type ShortLink struct {
	Account [32]byte // the account key of the owner (ed25519)
	Anchor  [32]byte // node ID of the anchor that keeps the full link
	Token   [16]byte
	Sum     [8]byte // the first bytes of SHA-256 of the full link kept there
	Secret  []byte  // the access secret of an invitation, nil for a contact link
	Node    string  // the entry line n=, as in a long link
}

// EncodeShortLink writes the short form.
func EncodeShortLink(l ShortLink) string {
	p := append(append([]byte(nil), l.Anchor[:]...), l.Token[:]...)
	s := linkPrefix + "v=2&k=" + b64.EncodeToString(l.Account[:]) + "&p=" + b64.EncodeToString(p) + "&h=" + b64.EncodeToString(l.Sum[:])
	if len(l.Secret) != 0 {
		s += "&s=" + b64.EncodeToString(l.Secret)
	}
	return WithEntryNode(s, l.Node)
}

// ParseShortLink parses a short link or its web form. ErrNotShort when there is no parameter k;
// any other error is a short link that is damaged. Unknown parameters are ignored.
func ParseShortLink(s string) (*ShortLink, error) {
	if len(s) > maxLink {
		return nil, ErrNotShort
	}
	q, err := linkQuery(s)
	if err != nil {
		return nil, ErrNotShort
	}
	vals := map[string]string{}
	nodes, short := 0, false
	var twice string
	for _, kv := range strings.Split(q, "&") {
		k, val, _ := strings.Cut(kv, "=")
		switch k {
		case "n":
			vals[k], nodes = val, nodes+1
		case "v", "k", "p", "h", "s", "card":
			if _, ok := vals[k]; ok {
				twice = k
			}
			vals[k] = val
			short = short || k == "k"
		}
	}
	switch {
	case !short:
		return nil, ErrNotShort
	case twice != "":
		return nil, badLink("%s twice", twice)
	case vals["v"] != "2":
		return nil, ErrOtherVersion
	}
	if _, ok := vals["card"]; ok {
		return nil, badLink("a card in a short link")
	}
	field := func(name string, n int) ([]byte, error) {
		raw, err := b64.DecodeString(vals[name])
		if err != nil || len(raw) != n {
			return nil, badLink("parameter %s", name)
		}
		return raw, nil
	}
	l := &ShortLink{}
	k, err := field("k", 32)
	if err != nil {
		return nil, err
	}
	p, err := field("p", 48)
	if err != nil {
		return nil, err
	}
	h, err := field("h", 8)
	if err != nil {
		return nil, err
	}
	copy(l.Account[:], k)
	copy(l.Anchor[:], p)
	copy(l.Token[:], p[32:])
	copy(l.Sum[:], h)
	if _, ok := vals["s"]; ok {
		if l.Secret, err = field("s", accessSecretN); err != nil {
			return nil, err
		}
	}
	if nodes == 1 {
		l.Node = entryLine(vals["n"])
	}
	return l, nil
}
