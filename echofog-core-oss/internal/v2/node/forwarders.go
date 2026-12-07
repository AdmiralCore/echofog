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
	"github.com/echofog/echofog-core/internal/v2/objects"
)

const (
	// secondForwarderEvery is the least time between two searches for another forwarder.
	secondForwarderEvery = time.Minute
	secondForwarderDials = 3
	secondForwarderTerm  = 30 * time.Second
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
	if r.Background() != BackgroundForeground || !r.track() {
		return
	}
	go func() {
		defer r.wg.Done()
		r.connectForwarder(m)
	}()
}

// connectForwarder opens a session to one mail server other than m, of another operator or network
// where there is one: the session stays and is a forwarder from then on.
func (r *Runtime) connectForwarder(m [32]byte) {
	var list []forwarderTraits
	for _, c := range r.cardBook.LatestCards(0) {
		if !anchorCard(c) || c.DeviceID == m || c.NodeID == m || c.NodeID == [32]byte(r.identity.NodeID) {
			continue
		}
		list = append(list, r.traitsOf(c.DeviceID, c))
	}
	dialer := mailboxDialer{r: r, opts: r.clientDialOpt}
	ordered := orderForwarders(r.traitsOf(m, r.cardBook.Latest(m)), list)
	for _, f := range ordered[:min(len(ordered), secondForwarderDials)] {
		ctx, cancel := context.WithTimeout(r.ctx, secondForwarderTerm)
		conn, err := dialer.Dial(ctx, f.device)
		cancel()
		if err == nil {
			_ = conn.Close()
			return
		}
	}
	select { // none at hand: ask for the cards of the listed anchors now
	case r.anchorKick <- struct{}{}:
	default:
	}
}

func (r *Runtime) ensureForwarders() {}
