package v2api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/entrymem"
	"github.com/echofog/echofog-core/internal/v2/mux"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/retry"
)

// EntryHost is what the entry service needs of whoever hosts it: where the user's choices are kept.
// The desktop keeps them in node.json (v2FileHost); a phone keeps them in its sealed store.
type EntryHost interface {
	// Country is the country choice kept: "" automatic, "none", or a two-letter code.
	Country() (string, error)
	// KeepCountry keeps the choice.
	KeepCountry(choice string) error
}

// Entry is the way into the network: the entry list, the known cards, the country the route policy
// decides by. It needs a runtime, the list and a host, not the desktop stack; the keeper is built from it.
// Any part may be missing (a facade that has not started): its methods then do nothing.
type Entry struct {
	rt   *v2node.Runtime
	boot *bootstrap.Manager
	log  *slog.Logger
	host EntryHost
	// dir is where a signed list update from a release manifest is placed ("": nowhere).
	dir string
	// deliver serialises the delivery of such a list.
	deliver *sync.Mutex
	// retry keeps the pauses of the entries of the user that have no session (RetryEntries).
	retry entryRetrier
	// mem keeps the nodes reached before (nil: no runtime, or the anonymous mode).
	mem *entrymem.Memory
	// kept is the running node as the memory sees it; set with mem.
	kept memoryHost
}

// EntryConfig is what a host gives to NewEntry. Any part may be missing (a facade that has not
// started): the service then does nothing with it.
type EntryConfig struct {
	Runtime *v2node.Runtime
	Boot    *bootstrap.Manager
	Log     *slog.Logger
	Host    EntryHost
	// Dir is where a signed list update from a release manifest is placed ("": nowhere).
	Dir string
	// Deliver serialises the delivery of such a list; nil: the service has its own.
	Deliver *sync.Mutex
	// Memory is the memory of reached nodes shared by the services of one stack; nil: its own.
	Memory *entrymem.Memory
}

// NewEntry makes the entry service.
func NewEntry(c EntryConfig) *Entry {
	d := c.Deliver
	if d == nil {
		d = &sync.Mutex{}
	}
	e := &Entry{rt: c.Runtime, boot: c.Boot, log: c.Log, host: c.Host, dir: c.Dir, deliver: d}
	if c.Runtime != nil && c.Boot != nil && !c.Boot.Anonymous() {
		if e.mem = c.Memory; e.mem == nil {
			e.mem = OpenEntryMemory(c.Runtime)
		}
		e.kept = runtimeMemory{rt: c.Runtime, log: c.Log}
	}
	return e
}

// Runtime is the runtime of the service, or nil.
func (e *Entry) Runtime() *v2node.Runtime { return e.rt }

// Country is the country choice the host keeps.
func (e *Entry) Country() (string, error) { return e.host.Country() }

// ErrNotBuilt is what the service answers while there is no runtime.
var ErrNotBuilt = errors.New("v2 ещё не собран")

// BootstrapUpdateFile is the file a signed list update from a release manifest is placed in, next to
// the settings: it replaces the build's official list when its seq is newer (T5.6).
const BootstrapUpdateFile = "bootstrap-update.bin"

func warn(log *slog.Logger, msg string, err error) {
	if log != nil {
		log.Warn(msg, "err", err)
	}
}

// KeeperOptions tune the keeper for its host. The zero value is the desktop's: any session will do,
// the interfaces tell the network, the pauses are the defaults.
type KeeperOptions struct {
	// EntrySession: the keeper wants a session with the entry node, not any session, and dials the
	// entry list only (a phone, E19-2).
	EntrySession bool
	// Probe replaces the probe of the interfaces (a phone cannot read them and is told of a change).
	Probe NetProbe
	// Interval is how often the keeper looks when nothing woke it; Timeout bounds one dial run;
	// MinBackoff and MaxBackoff bound the pause between runs that bring nothing; Stable is how long a
	// session must have lasted to be dialed again at once. Zero keeps the defaults.
	Interval, Timeout, MinBackoff, MaxBackoff, Stable time.Duration
	// Watching is told when the keeper begins to wait for the end of a session (tests).
	Watching func()
}

// AlwaysUp is the probe of a host that has no list of interfaces to read: there is always a network,
// and a change of it is told to the keeper (Keeper.NetworkChanged).
type AlwaysUp struct{}

// Snapshot is a network that never changes by itself.
func (AlwaysUp) Snapshot() (string, bool) { return "up", true }

// entrySession is the session with the entry node: whether an entry node is named, whether a session
// with one lives, and the channel of that session's end.
func (e *Entry) entrySession() (end <-chan struct{}, live, named bool) {
	if e.rt == nil {
		return nil, false, false
	}
	devices := e.EntryDevices()
	list := make([][32]byte, 0, len(devices))
	for d := range devices {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool { return bytes.Compare(list[i][:], list[j][:]) < 0 })
	for _, d := range list {
		named = true
		if ch, ok := e.rt.SessionEnd(v2node.DeviceID(d)); ok && !live {
			end, live = ch, true
		}
	}
	// with the entry nodes away, a node remembered from before stands in for them
	if named && !live {
		if ch, ok := e.standIn(); ok {
			return ch, true, true
		}
	}
	return end, live, named
}

// standIn is the session of a remembered node that stands in for the entry nodes: there are some, none
// of them has a session, and a remembered node has one.
func (e *Entry) standIn() (<-chan struct{}, bool) {
	if e.rt == nil || e.mem == nil {
		return nil, false
	}
	devices := e.EntryDevices()
	if len(devices) == 0 {
		return nil, false
	}
	for d := range devices {
		if _, ok := e.rt.SessionEnd(v2node.DeviceID(d)); ok {
			return nil, false
		}
	}
	for _, r := range e.mem.List() {
		if ch, ok := e.rt.SessionEnd(v2node.DeviceID(r.Device)); ok {
			return ch, true
		}
	}
	return nil, false
}

// KeeperConfig is the wiring of the connection keeper over this service.
func (e *Entry) KeeperConfig(log *slog.Logger, onChange func(LinkStatus), options ...KeeperOptions) KeeperConfig {
	var o KeeperOptions
	if len(options) > 0 {
		o = options[0]
	}
	probe := o.Probe
	if probe == nil {
		probe = Interfaces{}
	}
	cfg := e.keeperConfig(log, onChange, probe)
	cfg.interval, cfg.timeout, cfg.minBackoff, cfg.maxBackoff = o.Interval, o.Timeout, o.MinBackoff, o.MaxBackoff
	cfg.stable, cfg.watching = o.Stable, o.Watching
	if o.EntrySession {
		cfg.entrySession = e.entrySession
		// the entry list is the way in: a card the DHT happened to learn is not (no-entry shows then)
		cfg.hasRoute = func() bool { return e.boot != nil && len(e.boot.Entries()) > 0 }
	}
	return cfg
}

func (e *Entry) keeperConfig(log *slog.Logger, onChange func(LinkStatus), probe NetProbe) KeeperConfig {
	e.retry.mu.Lock()
	e.retry.jitter = retry.Jitter
	e.retry.mu.Unlock()
	return KeeperConfig{
		returnSpread:   retry.Spread,
		returned:       func(now time.Time) { e.retry.returned(now, retry.Spread) },
		log:            log,
		now:            e.rt.Clock().Now,
		probe:          probe,
		sessions:       e.rt.LiveCount,
		background:     e.rt.Background,
		dialCards:      e.DialCards,
		dialEntries:    e.DialEntries,
		retryEntries:   e.RetryEntries,
		dialRemembered: e.DialRemembered,
		remember:       e.Remember,
		hasRoute:       e.HasRoute,
		onChange:       onChange,
		beginRun:       e.rt.BeginDialRun,
		entryRetry:     e.rt.FirstEntryRetry,
		networkChanged: func(c context.Context) error {
			return e.rt.NetworkChanged(c, v2node.DialOpt{})
		},
	}
}

// knownCards are the peers the node already knows: the card book and the DHT routing table first,
// then the pex candidates.
func (e *Entry) KnownCards() []*objects.Card {
	if e.rt == nil {
		return nil
	}
	cands := e.rt.RedialCandidates(v2KeeperCandidates)
	if peers := e.rt.Peers(); peers != nil {
		seen := make(map[[32]byte]bool, len(cands))
		for _, c := range cands {
			seen[c.DeviceID] = true
		}
		for _, c := range peers.DialCandidates(v2KeeperCandidates, e.rt.Clock().Now()) {
			if c == nil || seen[c.DeviceID] || len(cands) >= v2KeeperCandidates {
				continue
			}
			seen[c.DeviceID] = true
			cands = append(cands, c)
		}
	}
	return cands
}

// EntryDevices are the devices the user's own entries name: a contact link or a device= line. A
// bare address names none.
func (e *Entry) EntryDevices() map[[32]byte]bool {
	out := map[[32]byte]bool{}
	if e.boot == nil {
		return out
	}
	for _, o := range e.boot.Custom() {
		switch {
		case !o.Enabled:
		case o.Entry.Kind == bootstrap.KindCard && o.Entry.Card != nil:
			out[o.Entry.Card.DeviceID] = true
		case o.Entry.Kind == bootstrap.KindDevice:
			out[o.Entry.Device] = true
		}
	}
	return out
}

// splitCards separates the cards of the named devices from the others.
func splitCards(cands []*objects.Card, devices map[[32]byte]bool) (others, named []*objects.Card) {
	for _, c := range cands {
		switch {
		case c == nil:
		case devices[c.DeviceID]:
			named = append(named, c)
		default:
			others = append(others, c)
		}
	}
	return others, named
}

// dialCards dials the known peers and stops at the first session. Those peers are already known,
// so this is the cheapest way back. A node of the user's own entry list is left to dialEntries: it
// is dialed again as on the first entry (Explicit), and a card dial under the country policy must
// not put its carrier pair into a backoff first.
func (e *Entry) DialCards(ctx context.Context) (int, string) {
	if e.rt == nil {
		return 0, ""
	}
	cands, _ := splitCards(e.KnownCards(), e.EntryDevices())
	class := ""
	for _, c := range cands {
		if c == nil {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, v2KeeperCardDial)
		_, _, err := e.rt.Session(dctx, v2node.DeviceID(c.DeviceID), v2node.DialOpt{Card: c})
		cancel()
		if err == nil {
			return 1, ""
		}
		class = v2node.DialFailureClass(err)
	}
	return 0, class
}

// keeperHost delegates a bootstrap run to the runtime and remembers the last failure class: the
// bootstrap service itself reports only counts.
type keeperHost struct {
	rt *v2node.Runtime

	mu    sync.Mutex
	class string
}

func (h *keeperHost) note(err error) {
	if err == nil {
		return
	}
	class := v2node.DialFailureClass(err)
	if class == "" {
		return
	}
	h.noteClass(class)
}

func (h *keeperHost) noteClass(class string) {
	if class == "" {
		return
	}
	h.mu.Lock()
	h.class = class
	h.mu.Unlock()
}

func (h *keeperHost) Session(ctx context.Context, peer v2node.DeviceID, opt v2node.DialOpt) (v2node.Peer, *mux.Session, error) {
	p, s, err := h.rt.Session(ctx, peer, opt)
	h.note(err)
	return p, s, err
}

func (h *keeperHost) NamedAddressBarred() bool { return h.rt.NamedAddressBarred() }

func (h *keeperHost) DialBootstrap(ctx context.Context, t v2node.BootstrapTarget, opt v2node.DialOpt) (*v2node.BootstrapResult, error) {
	res, err := h.rt.DialBootstrap(ctx, t, opt)
	h.note(err)
	return res, err
}

// dialCandidateCards follows the cards a bare bootstrap address answered with: such a card is a
// lead, not a verified peer, so it is dialed through the ordinary session path that checks it.
func dialCandidateCards(ctx context.Context, h bootstrap.Host, cands []bootstrap.Candidate) (int, string) {
	if h == nil {
		return 0, ""
	}
	class := ""
	for _, cand := range cands {
		if cand.Card == nil {
			continue
		}
		dctx, cancel := context.WithTimeout(ctx, v2KeeperCardDial)
		_, _, err := h.Session(dctx, v2node.DeviceID(cand.Card.DeviceID), v2node.DialOpt{Card: cand.Card})
		cancel()
		if err == nil {
			return 1, ""
		}
		class = v2node.DialFailureClass(err)
	}
	return 0, class
}

// dialBootstrapEntries runs one bootstrap pass over the entries and follows the cards of bare
// addresses: such a card is a lead, not a verified peer, so it is dialed through the ordinary
// session path that checks it.
func dialBootstrapEntries(ctx context.Context, h bootstrap.Host, entries []bootstrap.Entry, log *slog.Logger) (int, string) {
	rep := bootstrap.New(h, entries, time.Now).Log(log).Run(ctx)
	joined := rep.Joined
	class := ""
	if joined == 0 && len(rep.Candidates) > 0 {
		n, c := dialCandidateCards(ctx, h, rep.Candidates)
		joined += n
		class = c
	}
	return joined, class
}

// dialEntries dials the entry list, as the bootstrap service does at start; user entries stay
// Explicit and keep their own policy exemption.
func (e *Entry) DialEntries(ctx context.Context) (int, string) {
	if e.boot == nil || e.rt == nil {
		return 0, ""
	}
	entries := e.boot.Entries()
	if len(entries) == 0 {
		return 0, ""
	}
	h := &keeperHost{rt: e.rt}
	joined, class := dialBootstrapEntries(ctx, h, entries, e.log)
	if class != "" {
		h.noteClass(class)
	}
	h.mu.Lock()
	class = h.class
	h.mu.Unlock()
	if joined == 0 {
		// An entry line may be older than the card the node has published since: the card is the
		// last try, an ordinary dial under the policy. The class stays that of the entries.
		_, named := splitCards(e.KnownCards(), e.EntryDevices())
		leads := make([]bootstrap.Candidate, 0, len(named))
		for _, c := range named {
			leads = append(leads, bootstrap.Candidate{Card: c})
		}
		joined, _ = dialCandidateCards(ctx, e.rt, leads)
		if joined > 0 {
			class = ""
		}
	}
	return joined, class
}

// hasRoute says whether there is anything to dial: an entry in force or a known card.
func (e *Entry) HasRoute() bool {
	if e.boot != nil && len(e.boot.Entries()) > 0 {
		return true
	}
	if e.mem != nil && len(e.mem.Lines()) > 0 {
		return true
	}
	return len(e.KnownCards()) > 0
}

// ---- the entry list and the country ---------------------------------------------------------------

// checkedEntry parses the one line a check was asked for and says whether it is on the user's own
// list: the button takes official lines and unsaved ones too.
func (e *Entry) CheckedEntry(line string) (bootstrap.Entry, error) {
	es, err := bootstrap.Parse(strings.TrimSpace(line), e.rt.Clock().Now())
	if err != nil || len(es) != 1 {
		return bootstrap.Entry{}, fmt.Errorf("%w: entry", bootstrap.ErrList)
	}
	en := es[0]
	en.Listed = e.boot != nil && e.boot.Listed(en.Line)
	// the line is read anew: a node that came with a link stays marked, and gets no exemption
	en.FromLink = e.boot != nil && !en.Listed && e.boot.CameFromLink(en.Line)
	en.Consented = en.FromLink && e.boot.Consented(en.Line)
	return en, nil
}

// check dials one entry and reports whether it answered. The entry line, the address and the keys
// stay out of the log.
func (e *Entry) Check(line string) (bool, error) {
	return e.CheckWith(context.Background(), line)
}

// CheckWith is Check that ends with ctx too.
func (e *Entry) CheckWith(ctx context.Context, line string) (bool, error) {
	if e.rt == nil {
		return false, ErrNotBuilt
	}
	en, err := e.CheckedEntry(line)
	if err != nil {
		return false, err
	}
	svc := bootstrap.New(e.rt, []bootstrap.Entry{en}, e.rt.Clock().Now).Log(e.log)
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	return svc.Check(ctx, en), nil
}

// linkDial bounds the dial of the entry node of a link: the redemption of the link waits for it.
const linkDial = 10 * time.Second

// UseLinkLine keeps the entry line of a link being redeemed (bootstrap-list.md section 5) and, when
// it is new, dials it before the link is: it may be the only way to the owner of the link. A line
// that is refused is not stored; the link works without it. The line never reaches the log.
func (e *Entry) UseLinkLine(ctx context.Context, line string) {
	if e.boot == nil {
		return
	}
	en, added, err := e.boot.AddFromLink(line)
	if err != nil {
		if e.log != nil {
			e.log.Info("bootstrap: the entry node of a link was not kept")
		}
		return
	}
	if !added || e.rt == nil {
		return
	}
	dctx, cancel := context.WithTimeout(ctx, linkDial)
	defer cancel()
	dialBootstrapEntries(dctx, &keeperHost{rt: e.rt}, []bootstrap.Entry{en}, e.log)
}

// AllowLinkLine records the user's consent to dial the entry node of a link directly, and dials it.
func (e *Entry) AllowLinkLine(ctx context.Context, line string) error {
	if e.boot == nil || e.rt == nil {
		return ErrNotBuilt
	}
	en, err := e.boot.Consent(line)
	if err != nil {
		return err
	}
	dctx, cancel := context.WithTimeout(ctx, linkDial)
	defer cancel()
	dialBootstrapEntries(dctx, &keeperHost{rt: e.rt}, []bootstrap.Entry{en}, e.log)
	return nil
}

// applyList delivers the signed entry list of a release manifest (T5.6). The list is checked first
// (signature, term, seq): a refused list leaves the applied list and the old update file untouched.
// An accepted list is written next to node.json and consumed by OfferFile, so the startup path and
// the update path use the same rules. Only counts and the error class are logged.
func (e *Entry) ApplyList(raw []byte) {
	if len(raw) == 0 || e.boot == nil || e.dir == "" {
		return
	}
	e.deliver.Lock()
	defer e.deliver.Unlock()
	if err := e.boot.Check(raw); err != nil {
		if !errors.Is(err, bootstrap.ErrListStale) && e.log != nil {
			e.log.Warn("v2 bootstrap: the signed list in the manifest was refused", "err", err)
		}
		return
	}
	path := filepath.Join(e.dir, BootstrapUpdateFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		warn(e.log, "v2 bootstrap: writing the signed list update", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		warn(e.log, "v2 bootstrap: placing the signed list update", err)
		return
	}
	applied, err := e.boot.OfferFile(path)
	if err != nil {
		warn(e.log, "v2 bootstrap: the signed list update was refused", err)
		return
	}
	if applied && e.log != nil {
		e.log.Info("v2 bootstrap: signed list updated", "seq", e.boot.Seq())
	}
}

// setCountry keeps the country choice and applies it to the running node at once. The choice is
// already normalised by the caller.
func (e *Entry) SetCountry(choice string) error {
	if err := e.host.KeepCountry(choice); err != nil {
		return err
	}
	if e.rt != nil {
		e.rt.SetCountry(choice)
	}
	return nil
}
