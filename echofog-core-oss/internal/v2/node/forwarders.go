package node

// Which relay carries a deposit to the mailbox relay of the recipient (services.md 5.3). The one that
// forwards learns who writes and the mailbox relay learns to whom: they should not be one server, nor
// servers of one operator or one network. Nothing here is new on the wire.

import (
	"cmp"
	"context"
	"encoding/hex"
	"net/netip"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	// secondForwarderEvery is the least time between two searches asked for by a single hop.
	secondForwarderEvery = time.Minute
	forwarderEvery       = 30 * time.Second
	forwarderDials       = 3
	forwarderDialTerm    = 30 * time.Second
)

// forwarderTraits is what is known of a relay that may carry a deposit.
type forwarderTraits struct {
	device   [32]byte
	operator string       // who runs it; empty: not known
	network  netip.Prefix // the /16 or /32 of its address; zero: not known
}

// orderForwarders puts the relays that tell least to the mailbox relay m first: another operator
// before an unknown one before the same one, then another network before an unknown one before the
// same one.
func orderForwarders(m forwarderTraits, list []forwarderTraits) []forwarderTraits {
	rank := func(known, same bool) int {
		switch {
		case !known:
			return 1
		case same:
			return 2
		}
		return 0
	}
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b forwarderTraits) int {
		operator := func(f forwarderTraits) int {
			return rank(m.operator != "" && f.operator != "", m.operator == f.operator)
		}
		network := func(f forwarderTraits) int {
			return rank(m.network.IsValid() && f.network.IsValid(), m.network == f.network)
		}
		return cmp.Or(cmp.Compare(operator(a), operator(b)), cmp.Compare(network(a), network(b)))
	})
	return out
}

func (r *Runtime) traitsOf(device [32]byte, card *objects.Card) forwarderTraits {
	f := forwarderTraits{device: device}
	if card == nil {
		return f
	}
	if root := card.Body.GetCluster().GetRoot(); len(root) > 0 {
		f.operator = hex.EncodeToString(root)
	} else {
		for _, a := range r.signedList().Anchors {
			if a.Node == card.NodeID {
				f.operator = a.Operator
			}
		}
	}
	for _, a := range card.Addrs() {
		ip := attemptIP(a)
		if !ip.IsValid() {
			continue
		}
		bits := 16
		if ip.Is6() {
			bits = 32
		}
		f.network, _ = ip.Prefix(bits)
		break
	}
	return f
}

// preferForwarders orders the relays at hand for a deposit on the mailbox relay m. A relay of the
// node that m names is m itself under another name and is left out.
func (r *Runtime) preferForwarders(m [32]byte, offered []byte, via [][32]byte) [][32]byte {
	card := r.cardBook.Latest(m)
	if card == nil && len(offered) > 0 {
		if c, err := objects.VerifyCard(offered, r.clock.Now()); err == nil && c.DeviceID == m {
			card = c
		}
	}
	var list []forwarderTraits
	for _, v := range via {
		c := r.cardBook.Latest(v)
		if c != nil && c.NodeID == m {
			continue
		}
		list = append(list, r.traitsOf(v, c))
	}
	out := make([][32]byte, 0, len(list))
	for _, f := range orderForwarders(r.traitsOf(m, card), list) {
		out = append(out, f.device)
	}
	return out
}

// SingleHopMail counts the deposits that went to the mailbox relay itself, with no relay in between.
func (r *Runtime) SingleHopMail() uint64 { return r.singleHops.Load() }

// singleHop notes a deposit that had no forwarder and looks for one for the letters to come.
func (r *Runtime) singleHop(m [32]byte) {
	r.singleHops.Add(1)
	chat.Journal(r.log, "mail hop", "reason", "single-hop-mail", "relay", chat.ShortID(m[:]))
	now := r.clock.Now().UnixNano()
	last := r.secondForwarderAt.Load()
	if now-last < int64(secondForwarderEvery) || !r.secondForwarderAt.CompareAndSwap(last, now) {
		return
	}
	select {
	case r.forwarderKick <- struct{}{}:
	default:
	}
}

// keepForwarders keeps the goal of two mail relays of different networks connected while the node is
// in the foreground, until it ends.
func (r *Runtime) keepForwarders() {
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.forwarderKick:
		case <-time.After(forwarderEvery):
		}
		if r.Background() == BackgroundForeground {
			r.ensureForwarders()
		}
	}
}

// twoNetworks says whether the goal is met; a network that is not known counts as another one.
func twoNetworks(have []forwarderTraits) bool {
	return len(have) >= 2 && slices.ContainsFunc(have[1:], func(f forwarderTraits) bool {
		return !f.network.IsValid() || !have[0].network.IsValid() || f.network != have[0].network
	})
}

// ensureForwarders opens sessions to mail servers until the goal is met, of another operator or
// network than the first where there is one. The stream stays open, so the session is not idle.
func (r *Runtime) ensureForwarders() {
	var have []forwarderTraits
	connected := map[[32]byte]bool{}
	for _, c := range r.RelayCandidates() {
		if c.Connected && c.Flags&objects.FlagMailbox != 0 {
			connected[[32]byte(c.Device)] = true
			have = append(have, r.traitsOf(c.Device, r.cardBook.Latest(c.Device)))
		}
	}
	if twoNetworks(have) {
		return
	}
	var list []forwarderTraits
	for _, c := range r.cardBook.LatestCards(0) {
		if !anchorCard(c) || connected[c.DeviceID] || c.NodeID == [32]byte(r.identity.NodeID) {
			continue
		}
		list = append(list, r.traitsOf(c.DeviceID, c))
	}
	if len(have) > 0 {
		list = orderForwarders(have[0], list)
	}
	dialer := mailboxDialer{r: r, opts: r.clientDialOpt}
	dials := 0
	for _, f := range list {
		if dials == forwarderDials || twoNetworks(have) {
			break
		}
		if len(have) >= 2 && !twoNetworks([]forwarderTraits{have[0], f}) {
			continue // two are connected: only another network is worth a session
		}
		dials++
		ctx, cancel := context.WithTimeout(r.ctx, forwarderDialTerm)
		conn, err := dialer.Dial(ctx, f.device)
		cancel()
		if err == nil {
			have = append(have, f)
			r.holdForwarder(f.device, conn)
		}
	}
	if !twoNetworks(have) {
		select { // none at hand: ask for the cards of the listed anchors now
		case r.anchorKick <- struct{}{}:
		default:
		}
	}
}

func (r *Runtime) holdForwarder(device [32]byte, conn mailbox.Conn) {
	r.mu.Lock()
	old := r.forwarderConns[device]
	if r.forwarderConns == nil {
		r.forwarderConns = map[[32]byte]mailbox.Conn{}
	}
	r.forwarderConns[device] = conn
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}
