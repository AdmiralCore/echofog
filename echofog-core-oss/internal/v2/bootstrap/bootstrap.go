// Package bootstrap reads bootstrap lists and joins the network through them (T5.5).
//
// A list has one entry per line; empty lines and lines starting with '#' are ignored:
//
//	echofog://join?v=2&card=...                              the whole signed card (contact link)
//	noise3://HOST:PORT?mask=HEX64&device=HEX64               an address and the device ID that must answer
//	reality2-quic://HOST:PORT?mask=HEX64&sni=NAME[&device=]  the same for a camouflaged suite
//	noise3://HOST:PORT?mask=HEX64                            a bare address: no device ID, nothing is trusted
//
// The build has no baked-in addresses (OSS policy): the list comes from the user, a file or a flag.
// An invitation link is refused: its access secret must not sit in a shared list.
//
// What an entry gives the node (handshake.md section 4.2, wire.md section 1):
//   - a card entry is dialed with XK like any card and, once the session is authenticated, enters the
//     routing table through the normal session path;
//   - a device entry is dialed with XX and the expected device ID; only a result that the handshake
//     checked against that ID is used, and the node then joins through its card;
//   - a bare address is dialed with XX under a throwaway identity. The card it returns is only a
//     candidate: the service has no access to the routing table, the card book or the peer store, so
//     it cannot enter any of them as verified.
package bootstrap

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/links"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// Limits of a list.
const (
	MaxListBytes = 64 << 10
	MaxEntries   = 64
	MaxLineBytes = 8 << 10

	entryTimeout = 30 * time.Second
	workers      = 4
)

// ErrList reports a bad bootstrap list.
var ErrList = errors.New("bootstrap: bad list")

// entryError is why one line was refused. Its text may quote a part of the line, so a journal
// names only the reason class.
type entryError struct {
	reason string
	err    error
}

func (e *entryError) Error() string { return e.err.Error() }
func (e *entryError) Unwrap() error { return e.err }

func refuse(reason string, err error) error { return &entryError{reason: reason, err: err} }

// unusableReason says why a saved record is not exactly one usable entry, as a class that is safe
// for the journal. It is empty for a usable record.
func unusableReason(es []Entry, err error) string {
	var ee *entryError
	switch {
	case errors.As(err, &ee):
		return ee.reason
	case err != nil:
		return "bad-record"
	case len(es) == 0:
		return "no-record"
	case len(es) > 1:
		return "more-than-one"
	}
	return ""
}

// Kind is the kind of a list entry.
type Kind uint8

const (
	// KindCard is a contact link: the whole signed card.
	KindCard Kind = iota + 1
	// KindDevice is an address with the device ID that must answer on it.
	KindDevice
	// KindAddr is a bare address.
	KindAddr
)

// Entry is one parsed line of a bootstrap list.
type Entry struct {
	Kind Kind
	// Card is set for KindCard.
	Card *objects.Card
	// Device is set for KindDevice.
	Device [32]byte
	// Addr and Mask are set for KindDevice and KindAddr.
	Addr *pb.Addr
	Mask keys.AKey
	// Line is the entry as written in the list. It is kept for the UI and for de-duplication and
	// is never logged.
	Line string
	// Builtin is true for an entry of the signed official list; Index is then its 1-based number.
	// A log may name the number, never the line.
	Builtin bool
	Index   int
	// FromLink is true for a line that came with a join link (n=, bootstrap-list.md section 5).
	FromLink bool
	// Consented is true for a node from a link that the user agreed to connect to directly.
	Consented bool
	// Listed is set by a caller of Check for a line of the user's own list (Manager.Listed). Run
	// does not need it: its entries are the list in force.
	Listed bool
	// Remembered is true for a node this node reached before from a source it trusts. It is dialed as
	// an entry of the official list is: no exemption of the user's own lines, and no question of
	// consent, which is about a node somebody else named.
	Remembered bool
}

// Host is what the service needs from the runtime. *node.Runtime satisfies it.
type Host interface {
	Session(ctx context.Context, peer node.DeviceID, opt node.DialOpt) (node.Peer, *mux.Session, error)
	DialBootstrap(ctx context.Context, t node.BootstrapTarget, opt node.DialOpt) (*node.BootstrapResult, error)
}

// addressGate is the part of a Host that bars direct dials of addresses named by others.
type addressGate interface{ NamedAddressBarred() bool }

// barred says that e is not dialed: nobody signed a node from a link, so with a relay-only route it
// waits for the user's consent.
func (s *Service) barred(e Entry) bool {
	g, ok := s.host.(addressGate)
	return e.FromLink && !e.Consented && ok && g.NamedAddressBarred()
}

// Parse parses a bootstrap list at now. An error names the line.
func Parse(text string, now time.Time) ([]Entry, error) {
	if len(text) > MaxListBytes {
		return nil, fmt.Errorf("%w: larger than %d bytes", ErrList, MaxListBytes)
	}
	var out []Entry
	seen := make(map[string]struct{})
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > MaxLineBytes {
			return nil, fmt.Errorf("%w: line %d: %w", ErrList, i+1, refuse("too-long", errors.New("the line is too long")))
		}
		if _, dup := seen[line]; dup {
			continue
		}
		seen[line] = struct{}{}
		e, err := parseLine(line, now)
		if err != nil {
			return nil, fmt.Errorf("%w: line %d: %w", ErrList, i+1, err)
		}
		e.Line = line
		if len(out) == MaxEntries {
			return nil, fmt.Errorf("%w: more than %d entries", ErrList, MaxEntries)
		}
		out = append(out, e)
	}
	return out, nil
}

func parseLine(line string, now time.Time) (Entry, error) {
	if strings.HasPrefix(line, "echofog:") {
		p, err := links.Open(line, now)
		if err != nil {
			reason := "bad-link"
			if errors.Is(err, links.ErrExpired) {
				reason = "expired-link"
			}
			return Entry{}, refuse(reason, errors.New(links.UserMessage(err)))
		}
		if p.Kind != links.KindContact {
			return Entry{}, refuse("invitation-link", errors.New("an invitation link does not belong in a bootstrap list"))
		}
		return Entry{Kind: KindCard, Card: p.Card}, nil
	}
	return parseAddress(line)
}

var suiteByName = map[string]uint32{
	"noise3":        objects.SuiteNoise3,
	"reality2-quic": objects.SuiteReality2QUIC,
	"reality2-tcp":  objects.SuiteReality2TCP,
}

func parseAddress(line string) (Entry, error) {
	u, err := url.Parse(line)
	if err != nil || u.Scheme == "" {
		return Entry{}, refuse("not-an-entry", errors.New("not a bootstrap entry"))
	}
	suite, ok := suiteByName[u.Scheme]
	if !ok {
		return Entry{}, refuse("unknown-suite", fmt.Errorf("unknown suite %q", u.Scheme))
	}
	host := u.Hostname()
	port, perr := strconv.ParseUint(u.Port(), 10, 16)
	if host == "" || perr != nil || port == 0 || len(host) > 253 {
		return Entry{}, refuse("bad-address", errors.New("bad host or port"))
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.Fragment != "" {
		return Entry{}, refuse("bad-address", errors.New("unexpected parts in the address"))
	}
	q := u.Query()
	mask, err := hexN(q.Get("mask"), 32)
	if err != nil {
		return Entry{}, refuse("bad-mask", fmt.Errorf("mask: %v", err))
	}
	a := &pb.Addr{Suite: suite, Host: host, Port: uint32(port), Mask: 1, Flags: objects.AddrFlagBootstrap}
	if suite != objects.SuiteNoise3 {
		sni := q.Get("sni")
		if sni == "" || len(sni) > 253 {
			return Entry{}, refuse("sni-required", errors.New("sni is required"))
		}
		a.Params, err = objects.Marshal(&pb.SuiteParams{Sni: sni})
		if err != nil {
			return Entry{}, err
		}
	}
	e := Entry{Kind: KindAddr, Addr: a, Mask: keys.New(keys.X25519, mask)}
	if d := q.Get("device"); d != "" {
		id, err := hexN(d, 32)
		if err != nil {
			return Entry{}, refuse("bad-device", fmt.Errorf("device: %v", err))
		}
		e.Kind = KindDevice
		copy(e.Device[:], id)
	}
	return e, nil
}

func hexN(s string, n int) ([]byte, error) {
	if len(s) != 2*n {
		return nil, fmt.Errorf("want %d hex digits", 2*n)
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, errors.New("not hex")
	}
	return b, nil
}

// Candidate is a card learned through a bare address: nothing in it is trusted. It may be used
// only as a lead to verify through other, authenticated sessions.
type Candidate struct {
	Card *objects.Card
}

// Report is the outcome of one Run.
type Report struct {
	// Joined counts entries through which the node holds an authenticated session.
	Joined int
	// Candidates are the cards of bare addresses.
	Candidates []Candidate
	// Failed counts entries that gave nothing.
	Failed int
}

// Service joins the network through a list.
type Service struct {
	host    Host
	entries []Entry
	log     *slog.Logger
}

// New returns a service over host.
func New(host Host, entries []Entry, _ func() time.Time) *Service {
	return &Service{host: host, entries: entries, log: slog.Default()}
}

// Log sets the logger of the service (nil keeps the default).
func (s *Service) Log(l *slog.Logger) *Service {
	if l != nil {
		s.log = l
	}
	return s
}

// Run dials every entry once, at most four at a time, each under a 30 s limit.
func (s *Service) Run(ctx context.Context) Report {
	var (
		mu  sync.Mutex
		rep Report
		wg  sync.WaitGroup
	)
	sem := make(chan struct{}, workers)
loop:
	for _, e := range s.entries {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(e Entry) {
			defer wg.Done()
			defer func() { <-sem }()
			ectx, cancel := context.WithTimeout(ctx, entryTimeout)
			defer cancel()
			cand, joined := s.one(ectx, e)
			s.logOutcome(e, cand != nil, joined)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case joined:
				rep.Joined++
			case cand != nil:
				rep.Candidates = append(rep.Candidates, Candidate{Card: cand})
			default:
				rep.Failed++
			}
		}(e)
	}
	wg.Wait()
	return rep
}

// logOutcome records what one entry gave. A built-in entry is named by its number only; the list
// line, an address or a card id never reaches the log.
func (s *Service) logOutcome(e Entry, candidate, joined bool) {
	if s.log == nil {
		return
	}
	attrs := []any{}
	if e.Builtin {
		attrs = append(attrs, "builtin", e.Index)
	}
	switch {
	case joined:
		s.log.Info("bootstrap: joined", attrs...)
	case candidate:
		s.log.Debug("bootstrap: a bare address answered with a candidate", attrs...)
	default:
		s.log.Debug("bootstrap: entry gave nothing", attrs...)
	}
}

// Check dials one entry and reports whether it answered. It writes no address to the log.
func (s *Service) Check(ctx context.Context, e Entry) bool {
	if s.barred(e) {
		return false
	}
	ectx, cancel := context.WithTimeout(ctx, entryTimeout)
	defer cancel()
	switch e.Kind {
	case KindCard:
		if err := s.join(ectx, e.Card, checkDial(e)); err != nil {
			s.logRefusal(e, err)
			return false
		}
		return true
	case KindDevice:
		dev := node.DeviceID(e.Device)
		res, err := s.host.DialBootstrap(ectx, node.BootstrapTarget{Addr: e.Addr, Mask: e.Mask, Expected: &dev}, checkDial(e))
		if err != nil {
			s.logRefusal(e, err)
			return false
		}
		return res != nil && res.Verified && res.Card != nil && res.Card.DeviceID == e.Device
	case KindAddr:
		res, err := s.host.DialBootstrap(ectx, node.BootstrapTarget{Addr: e.Addr, Mask: e.Mask}, checkDial(e))
		if err != nil {
			s.logRefusal(e, err)
			return false
		}
		return res != nil && res.Card != nil
	}
	return false
}

// one dials one entry. It returns the candidate card of a bare address, or joined for an
// authenticated session. The error of a failed dial is classified in the log and never swallowed
// silently: "no route", "policy", "timeout" and "no-answer" are different problems.
func (s *Service) one(ctx context.Context, e Entry) (cand *objects.Card, joined bool) {
	if s.barred(e) {
		s.logRefusal(e, node.ErrRelayRequired)
		return nil, false
	}
	switch e.Kind {
	case KindCard:
		if err := s.join(ctx, e.Card, userDial(e.own())); err != nil {
			s.logRefusal(e, err)
			return nil, false
		}
		return nil, true
	case KindDevice:
		dev := node.DeviceID(e.Device)
		res, err := s.host.DialBootstrap(ctx, node.BootstrapTarget{Addr: e.Addr, Mask: e.Mask, Expected: &dev}, userDial(e.own()))
		if err != nil {
			s.logRefusal(e, err)
			return nil, false
		}
		if res == nil || !res.Verified || res.Card == nil || res.Card.DeviceID != e.Device {
			return nil, false
		}
		if err := s.join(ctx, res.Card, userDial(e.own())); err != nil {
			s.logRefusal(e, err)
			return nil, false
		}
		return nil, true
	case KindAddr:
		res, err := s.host.DialBootstrap(ctx, node.BootstrapTarget{Addr: e.Addr, Mask: e.Mask}, userDial(e.own()))
		if err != nil {
			s.logRefusal(e, err)
			return nil, false
		}
		if res == nil || res.Card == nil {
			return nil, false
		}
		// Not verified, whatever the result says.
		return res.Card, false
	}
	return nil, false
}

// logRefusal writes the class of a failed entry. A built-in entry may be named by its number; a
// user's line, its address and its keys never reach the log.
func (s *Service) logRefusal(e Entry, err error) {
	attrs := []any{"class", node.DialFailureClass(err)}
	if e.Builtin {
		attrs = append(attrs, "builtin", e.Index)
	}
	s.log.Debug("bootstrap: entry refused", attrs...)
}

// userDial are the options of a dial of an entry: a line the user added is theirs to name
// (Explicit), and its node is one of their entry nodes (EntryNode). The official list is neither.
// A dial of any list is a ListEntry.
func userDial(user bool) node.DialOpt {
	return node.DialOpt{Explicit: user, EntryNode: user, ListEntry: true}
}

// own reports a line the user added by hand: neither the official list, nor one that came with a
// link, nor a remembered one.
func (e Entry) own() bool { return !e.Builtin && !e.FromLink && !e.Remembered }

// checkDial are the options of a check. The "check" button takes any line, an official or an
// unsaved one too: only a line of the user's own list names an entry node.
func checkDial(e Entry) node.DialOpt {
	opt := userDial(e.own())
	opt.EntryNode = opt.EntryNode && e.Listed
	opt.ListEntry = false // a check is not a try to get in
	return opt
}

func (s *Service) join(ctx context.Context, card *objects.Card, opt node.DialOpt) error {
	if card == nil {
		return errors.New("bootstrap: no card")
	}
	opt.Card = card
	_, _, err := s.host.Session(ctx, node.DeviceID(card.DeviceID), opt)
	return err
}
