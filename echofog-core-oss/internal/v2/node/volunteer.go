package node

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/portmap"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/service"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// The voluntary anchors (K10): the check a node passes before it is offered the role, and the watch
// a node keeps over the volunteers it may receive its mail on.

const (
	// VolunteerCheckEvery is the time between two checks of a candidate.
	VolunteerCheckEvery = 30 * time.Minute
	// volunteerProbation is how long a record must have been known before it is chosen from.
	volunteerProbation = 7 * 24 * time.Hour
	// volunteerMinChecks: a share of fewer checks says nothing (a day of a node that runs).
	volunteerMinChecks = 48
	// volunteerAlivePercent of the checks a candidate answers.
	volunteerAlivePercent = 95
	// volunteerWindow is how many of the last checks count: two weeks of a node that runs.
	volunteerWindow = 672
	// maxVolunteers bounds the candidates watched; volunteerForget drops those no longer found.
	maxVolunteers   = 64
	volunteerForget = 30 * 24 * time.Hour
)

var volunteersKey = []byte("volunteers")

// The steps of the self-check.
const (
	CheckPublicIP = "public-ip" // a public address of its own
	CheckPort     = "port"      // the UDP port is open, by itself or mapped on the router
	CheckOutside  = "outside"   // a node of ours reached it from outside
	CheckAlwaysOn = "always-on" // the person says the computer stays on
)

// SelfCheckInput is what the self-check looks at.
type SelfCheckInput struct {
	Public   netip.Addr
	PortOpen bool
	// Outside asks a node of ours to reach this one and checks its signed answer; nil: nothing
	// can ask, and the check fails.
	Outside  func(context.Context) error
	AlwaysOn bool
}

// SelfCheckResult is its answer: Failed names the steps that did not pass, in their order.
type SelfCheckResult struct {
	Offer  bool
	Failed []string
	// RetryIn is set when no anchor would probe yet: how long until one does.
	RetryIn time.Duration
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

// SelfCheck says whether the volunteer role may be offered: only when every step passes.
func SelfCheck(ctx context.Context, in SelfCheckInput) SelfCheckResult {
	var res SelfCheckResult
	step := func(name string, ok bool) {
		if !ok {
			res.Failed = append(res.Failed, name)
		}
	}
	ip := in.Public.Unmap()
	step(CheckPublicIP, ip.IsGlobalUnicast() && !ip.IsPrivate() && !carrierNAT.Contains(ip))
	step(CheckPort, in.PortOpen)
	step(CheckOutside, in.Outside != nil && in.Outside(ctx) == nil)
	step(CheckAlwaysOn, in.AlwaysOn)
	res.Offer = len(res.Failed) == 0
	return res
}

// VolunteerBookConfig configures a VolunteerBook.
type VolunteerBookConfig struct {
	Now func() time.Time
	// KV keeps what was seen over a restart; nil: it is not kept.
	KV store.KV
	// Found are the voluntary anchors whose record is known now.
	Found func() []AnchorCandidate
	// Ours are the anchors of the signed list; nil: not asked.
	Ours func() [][32]byte
	// Alive asks an anchor whether it answers.
	Alive func(context.Context, [32]byte) bool
	// Report hears about ours (AnchorChooser.Report): with two volunteers chosen nothing else
	// polls them.
	Report func([32]byte, bool)
}

// watched is what a node itself has seen of a candidate.
type watched struct {
	First, Last int64  // the first sight of its record and the last check, unix seconds
	Checks      string // the last checks, '1' answered
}

// VolunteerBook watches the candidates: Check is run every VolunteerCheckEvery.
type VolunteerBook struct {
	cfg VolunteerBookConfig

	mu   sync.Mutex
	seen map[string]watched // by the hex of the ID
}

// NewVolunteerBook builds a book from what the store holds.
func NewVolunteerBook(cfg VolunteerBookConfig) *VolunteerBook {
	b := &VolunteerBook{cfg: cfg}
	if cfg.KV != nil {
		if raw, err := cfg.KV.Get(volunteersKey); err == nil {
			_ = json.Unmarshal(raw, &b.seen)
		}
	}
	if b.seen == nil {
		b.seen = map[string]watched{}
	}
	return b
}

// Check runs one round: ours are asked and told to Report, every candidate due is asked and the
// answer kept.
func (b *VolunteerBook) Check(ctx context.Context) {
	if b.cfg.Ours != nil && b.cfg.Report != nil {
		for _, id := range b.cfg.Ours() {
			ok := b.cfg.Alive(ctx, id)
			if ctx.Err() != nil {
				return
			}
			b.cfg.Report(id, ok)
		}
	}
	for _, c := range b.cfg.Found() {
		key, now := hex.EncodeToString(c.ID[:]), b.cfg.Now()
		b.mu.Lock()
		w, known := b.seen[key]
		full := !known && len(b.seen) >= maxVolunteers
		b.mu.Unlock()
		if full || known && now.Sub(time.Unix(w.Last, 0)) < VolunteerCheckEvery {
			continue
		}
		answer := "0"
		if b.cfg.Alive(ctx, c.ID) {
			answer = "1"
		}
		if ctx.Err() != nil {
			return // cut short: not a failure of the candidate
		}
		if !known {
			w.First = now.Unix()
		}
		w.Last, w.Checks = now.Unix(), w.Checks+answer
		w.Checks = w.Checks[max(0, len(w.Checks)-volunteerWindow):]
		b.mu.Lock()
		b.seen[key] = w
		b.mu.Unlock()
	}
	b.save()
}

func (b *VolunteerBook) save() {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.cfg.Now()
	for key, w := range b.seen {
		if now.Sub(time.Unix(w.Last, 0)) > volunteerForget {
			delete(b.seen, key)
		}
	}
	if b.cfg.KV == nil {
		return
	}
	if raw, err := json.Marshal(b.seen); err == nil {
		_ = b.cfg.KV.Put(volunteersKey, raw) // lost, the probation starts over
	}
}

// Pool are the candidates that served their probation; it is the Volunteers of an AnchorChooser.
func (b *VolunteerBook) Pool() []AnchorCandidate {
	found := b.cfg.Found()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []AnchorCandidate
	for _, c := range found {
		w, ok := b.seen[hex.EncodeToString(c.ID[:])]
		if !ok || b.cfg.Now().Sub(time.Unix(w.First, 0)) < volunteerProbation || len(w.Checks) < volunteerMinChecks {
			continue
		}
		if strings.Count(w.Checks, "1")*100 < volunteerAlivePercent*len(w.Checks) {
			continue
		}
		c.Volunteer = true
		out = append(out, c)
	}
	return out
}

// VolunteerRole is the mail server of a volunteer: what it may take, and whether the role is over.
type VolunteerRole struct {
	// Disk and TrafficPerDay are the owner's caps in bytes; 0 is the default one.
	Disk, TrafficPerDay int64
	// Draining: the role was turned off, the queues held live to their term and no new one is taken.
	Draining bool
}

// volunteerFirstCheck is how long after the start the first round of the book waits.
const volunteerFirstCheck = time.Minute

// volunteerAnswerTimeout bounds one question of a round.
const volunteerAnswerTimeout = 20 * time.Second

// volunteerCandidate reads a volunteer's anchor out of a card: the public card of a user's node
// (a server of ours is of role server) that holds mail and names a reality2-quic address. Its
// provider is the network of that address: no autonomous system numbers are at hand.
func volunteerCandidate(c *objects.Card) (AnchorCandidate, bool) {
	if c.Scope != objects.ScopePublic || c.Role() != objects.RoleUser || c.Body.GetFlags()&objects.FlagMailbox == 0 {
		return AnchorCandidate{}, false
	}
	for _, a := range c.Body.GetAddrs() {
		ip, err := netip.ParseAddr(a.GetHost())
		if a.GetSuite() != objects.SuiteReality2QUIC || err != nil || !relay.PublicAddr(ip.Unmap()) {
			continue
		}
		ip = ip.Unmap()
		wide, narrow := 16, 24
		if ip.Is6() {
			wide, narrow = 32, 48
		}
		return AnchorCandidate{ID: c.DeviceID, Volunteer: true, SecondOnly: true, Owner: hex.EncodeToString(c.NodeID[:]),
			Provider: netip.PrefixFrom(ip, wide).Masked().String(), Net24: netip.PrefixFrom(ip, narrow).Masked().String()}, true
	}
	return AnchorCandidate{}, false
}

// volunteerOf reads the volunteer's anchor the node holds a public card of; one of the signed list
// is ours whatever its card says.
func (r *Runtime) volunteerOf(device [32]byte) (AnchorCandidate, bool) {
	c := r.cardBook.Get(device, objects.ScopePublic, nil)
	if c == nil || c.NodeID == [32]byte(r.identity.NodeID) || r.listedAnchor(c.NodeID) {
		return AnchorCandidate{}, false
	}
	return volunteerCandidate(c)
}

// volunteersFound are the volunteers' anchors whose record the node holds.
func (r *Runtime) volunteersFound() (out []AnchorCandidate) {
	for _, c := range r.cardBook.LatestCards(0) {
		if a, ok := r.volunteerOf(c.DeviceID); ok {
			out = append(out, a)
		}
	}
	return out
}

// anchorAlive asks an anchor for its mailbox.
func (r *Runtime) anchorAlive(ctx context.Context, id [32]byte) bool {
	ctx, cancel := context.WithTimeout(ctx, volunteerAnswerTimeout)
	defer cancel()
	_, st, err := r.Open(ctx, DeviceID(id), service.Mailbox, r.clientDialOpt(id))
	if err != nil {
		return false
	}
	st.Close()
	return true
}

// watchVolunteers runs the rounds of the book until the node ends. Without a candidate nobody is
// asked: ours are polled for their mail anyway.
func (r *Runtime) watchVolunteers(book *VolunteerBook) {
	defer r.wg.Done()
	wait := volunteerFirstCheck
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = VolunteerCheckEvery
		if r.Background() != BackgroundSuspended && len(r.volunteersFound()) > 0 {
			book.Check(r.ctx)
		}
	}
}

// maxReachAsked is how many anchors one self-check asks to reach the node.
const maxReachAsked = 3

// VolunteerSelfCheck runs the self-check of this node: its public address, its noise3 port, whether
// an anchor of ours reaches it there, and the word of its owner that the computer stays on.
func (r *Runtime) VolunteerSelfCheck(ctx context.Context, alwaysOn bool) SelfCheckResult {
	public, _ := r.PublicAddr()
	public = public.Unmap()
	port := r.listenedPort()
	reach, wait := ErrNotReached, time.Duration(0)
	if public.IsValid() && port != 0 {
		reach, wait = r.reachedByAnAnchor(ctx, netip.AddrPortFrom(public, port))
	}
	res := SelfCheck(ctx, SelfCheckInput{Public: public, AlwaysOn: alwaysOn,
		PortOpen: port != 0 && (reach == nil || localAddr(public) || r.mappedExternal(port)),
		Outside:  func(context.Context) error { return reach },
	})
	res.RetryIn = wait
	return res
}

// reachedByAnAnchor asks the anchors of ours to reach the node at addr, unless one did a short
// while ago. wait is set when none said anything of the address because it is too early to ask.
func (r *Runtime) reachedByAnAnchor(ctx context.Context, addr netip.AddrPort) (reach error, wait time.Duration) {
	if r.reachSeen.stillPassed(addr, r.clock.Now()) {
		return nil, 0
	}
	pool := r.anchorPool(func() (out []AnchorCandidate) {
		if r.cfg.MailboxRelays != nil {
			for _, id := range r.cfg.MailboxRelays() {
				out = append(out, AnchorCandidate{ID: id})
			}
		}
		return out
	})
	ours := pool()
	reach = ErrNotReached
	said := false // an anchor did try the address
	for _, a := range ours[:min(len(ours), maxReachAsked)] {
		err := r.ProbeReach(ctx, DeviceID(a.ID), addr, r.clientDialOpt(a.ID))
		if err == nil {
			r.reachSeen.pass(addr, r.clock.Now())
			return nil, 0
		}
		reach = err
		var later *ProbeLater
		switch {
		case errors.As(err, &later):
			if wait == 0 || later.Wait < wait {
				wait = later.Wait
			}
		case errors.Is(err, ErrNotReached):
			said = true
		}
	}
	if said {
		wait = 0
	}
	return reach, wait
}

// listenedPort is the noise3 port the node's cards name, 0 when it listens nowhere.
func (r *Runtime) listenedPort() uint16 {
	if len(r.cfg.Listeners)+len(r.cfg.ListenerSources) == 0 {
		return 0
	}
	ic, err := r.cfg.Cards.Current(r.ctx, objects.ScopePeer)
	if err != nil {
		return 0
	}
	card, err := objects.VerifyCard(ic.Envelope, r.clock.Now())
	if err != nil {
		return 0
	}
	for _, a := range card.Body.GetAddrs() {
		if a.GetSuite() == objects.SuiteNoise3 {
			return uint16(a.GetPort())
		}
	}
	return 0
}

// localAddr says that the address is one of this machine: no router is in the way.
func localAddr(ip netip.Addr) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(n.IP); ok && own.Unmap() == ip {
				return true
			}
		}
	}
	return false
}

// mappedExternal says that the router forwards this UDP port.
func (r *Runtime) mappedExternal(port uint16) bool {
	if r.pm == nil {
		return false
	}
	for _, c := range r.pm.Candidates() {
		if c.Proto == portmap.UDP && c.External.Port() == port {
			return true
		}
	}
	return false
}
