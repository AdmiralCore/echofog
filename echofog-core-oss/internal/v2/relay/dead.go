package relay

import (
	"net/netip"
	"sync"
	"time"
)

// DeadSet remembers the relays whose circuit died, for DeadCooldown. A rebuilt circuit must not be
// asked of the relay that just went away (its session in the table may outlive it by seconds), and
// preferably not of a relay in the same network: the failure may be the network's, not the node's.
type DeadSet struct {
	mu   sync.Mutex
	dead map[[32]byte]deadRelay
}

type deadRelay struct {
	device [32]byte
	at     time.Time
	wide   []netip.Prefix
}

// Mark records that the relay (node, device) died at now. wide are the /16 (IPv6 /24) networks of
// its addresses, as far as they are known.
func (d *DeadSet) Mark(node, device [32]byte, wide []netip.Prefix, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dead == nil {
		d.dead = map[[32]byte]deadRelay{}
	}
	d.dead[node] = deadRelay{device: device, at: now, wide: wide}
}

// Active returns the node and device IDs of the relays that died less than DeadCooldown ago, and
// the networks they were in. Older entries are forgotten.
func (d *DeadSet) Active(now time.Time) (exclude map[[32]byte]struct{}, avoid []netip.Prefix) {
	d.mu.Lock()
	defer d.mu.Unlock()
	exclude = map[[32]byte]struct{}{}
	for n, r := range d.dead {
		if now.Sub(r.at) >= DeadCooldown {
			delete(d.dead, n)
			continue
		}
		exclude[n] = struct{}{}
		exclude[r.device] = struct{}{}
		avoid = append(avoid, r.wide...)
	}
	return exclude, avoid
}

// WideOf is the /16 (IPv6 /24) network of an address.
func WideOf(a netip.Addr) netip.Prefix {
	a = a.Unmap()
	if a.Is4() {
		return netip.PrefixFrom(a, 16).Masked()
	}
	return netip.PrefixFrom(a, 24).Masked()
}
