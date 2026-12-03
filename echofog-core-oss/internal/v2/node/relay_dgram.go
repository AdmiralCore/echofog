package node

// Media over a relay as datagrams (services.md §6.2, feature relay-datagram). A stream circuit carries
// the end-to-end session of two nodes through a relay; once the session has the feature, its dialer
// asks the relay for a datagram circuit to the same peer and names it to the peer in DGRAM_ATTACH. The
// peer holds the circuit it was offered until the frame names it, attaches it to the path and answers.
// From then on the media of that path rides the session with the relay as RELAY_DGRAM; the stream
// circuit stays, for what is not media and as the way back.

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/relay"
	"github.com/echofog/echofog-core/internal/v2/session"
)

const (
	// dgAttachWait is how long the dialer waits for the peer's DGRAM_ATTACH before it gives the circuit up.
	dgAttachWait = 10 * time.Second
	// dgHoldWait is how long a node holds a datagram circuit that no DGRAM_ATTACH has named.
	dgHoldWait = 5 * time.Second
	// maxHeldDgram is how many unnamed datagram circuits a node holds at once, whatever the sources.
	maxHeldDgram = 8
	// dgOfferTries and dgOfferPause: how often, and how far apart, a circuit refused as unavailable is asked for.
	dgOfferTries = 8
	dgOfferPause = 250 * time.Millisecond
	// minDgramRoom is the least room of the session with the relay that makes a datagram circuit worth it.
	minDgramRoom = 200
)

// dgramState is the datagram circuits of a node and what waits for a name.
type dgramState struct {
	hub *relay.Hub

	mu   sync.Mutex
	out  map[dgOutKey]*dgOut // circuits this node opened and waits for the peer to name back
	held map[dgHeldKey]*dgHeld
	// attachSeen counts the DGRAM_ATTACH frames of authenticated peers the node has handled.
	attachSeen atomic.Uint64
}

type dgOutKey struct {
	sess *mux.Session
	cid  uint64
}

type dgOut struct {
	circ   *relay.Circuit
	dc     *relay.DatagramCircuit
	pathID uint64
	timer  *time.Timer
}

// names reports whether a DGRAM_ATTACH for the path pathID, whose carrier is circ, names this circuit:
// the circuit this node opened for exactly that path of the session, no other.
func (o *dgOut) names(circ *relay.Circuit, pathID uint64) bool {
	return o.circ == circ && o.pathID == pathID
}

type dgHeldKey struct {
	relay [32]byte // the device of the relay that offered the circuit
	cid   uint64
}

type dgHeld struct {
	dc     *relay.DatagramCircuit
	source [32]byte
	link   *relay.HopDatagrams
	timer  *time.Timer
}

func newDgramState() *dgramState {
	return &dgramState{hub: relay.NewHub(), out: map[dgOutKey]*dgOut{}, held: map[dgHeldKey]*dgHeld{}}
}

// hopDatagrams is a session with a relay as a datagram circuit uses it; nil when the session takes no
// datagrams as such or has too little room.
func hopDatagrams(est *session.Established) *relay.HopDatagrams {
	if est == nil || est.Session == nil || !est.Session.NativeDatagrams() || est.Session.DatagramRoom(frame.DgramRelay) < minDgramRoom {
		return nil
	}
	s := est.Session
	return &relay.HopDatagrams{
		Send:      s.SendDatagram,
		SendClass: s.SendDatagramClass,
		Max:       func() int { return s.DatagramRoom(frame.DgramRelay) },
		Offer:     s.OfferMedia,
	}
}

// offerDatagrams opens a datagram circuit beside the stream circuit circ of est, if both ends can,
// and names it to the peer. Whatever fails leaves the stream circuit as it was.
func (c *relayClient) offerDatagrams(est *session.Established, circ *relay.Circuit, hop relay.Hop, target [32]byte, opt relay.ConnectOptions) {
	r := c.r
	if circ == nil || hop.Datagrams == nil || !est.HasFeature(frame.FeatureRelayDatagram) || !r.track() {
		return
	}
	go func() {
		defer r.wg.Done()
		// the context lives as long as the circuit (its anchor stream is opened with it); only the
		// asking is bounded in time
		ctx, cancel := context.WithCancel(r.ctx)
		asking := time.AfterFunc(dgAttachWait, cancel)
		opt.WantAddr = false
		var dc *relay.DatagramCircuit
		var err error
		// the peer may not have this session in its table yet and refuses a circuit it cannot pair: ask again
		for try := 0; try < dgOfferTries; try++ {
			if dc, err = relay.DialDatagram(ctx, hop.Open, r.dg.hub, hop.Datagrams.Send, hop.Node, target, opt); err == nil {
				break
			}
			var refused *relay.RefusedError
			if !errors.As(err, &refused) || refused.Reason != relay.ReasonUnavailable {
				asking.Stop()
				cancel()
				return
			}
			select {
			case <-time.After(dgOfferPause):
			case <-ctx.Done():
				cancel()
				return
			}
		}
		asking.Stop()
		if err != nil {
			cancel()
			return
		}
		go func() { // the context ends with the circuit
			<-dc.Done()
			cancel()
		}()
		dc.SetLink(hop.Datagrams)
		pid, ok := est.Session.PathIDOfCarrier(circ)
		if !ok {
			dc.Close()
			return
		}
		key := dgOutKey{est.Session, dc.CID()}
		o := &dgOut{circ: circ, dc: dc, pathID: pid}
		o.timer = time.AfterFunc(dgAttachWait, func() { c.dropOut(key, o) })
		r.dg.mu.Lock()
		r.dg.out[key] = o
		r.dg.mu.Unlock()
		a := frame.DgramAttach{PathID: pid, CID: dc.CID(), MaxPayload: uint32(max(hop.Datagrams.Max(), 0))}
		if err := est.Session.SendControl(frame.TypeDgramAttach, 0, a.Append(nil)); err != nil {
			c.dropOut(key, o)
		}
	}()
}

func (c *relayClient) dropOut(key dgOutKey, o *dgOut) {
	r := c.r
	r.dg.mu.Lock()
	cur := r.dg.out[key]
	if cur == o {
		delete(r.dg.out, key)
	}
	r.dg.mu.Unlock()
	if cur == o {
		o.timer.Stop()
		o.dc.Close()
	}
}

// mayHoldDatagrams says whether this node accepts a datagram circuit a relay offers for source: there
// is a live end-to-end session with that node that negotiated the feature, and fewer than the limit are
// held.
func (c *relayClient) mayHoldDatagrams(source []byte) bool {
	r := c.r
	if len(source) != 32 || r.table == nil {
		return false
	}
	live := false
	for _, e := range r.table.Sessions() {
		if e != nil && e.Peer != nil && e.Session != nil && liveSession(e) && e.Peer.NodeID == [32]byte(source) &&
			e.HasFeature(frame.FeatureRelayDatagram) {
			live = true
			break
		}
	}
	if !live {
		return false
	}
	r.dg.mu.Lock()
	defer r.dg.mu.Unlock()
	return len(r.dg.held) < maxHeldDgram
}

// hold keeps a datagram circuit a relay offered until DGRAM_ATTACH names it, at most dgHoldWait and one
// per source: a later offer from the same node replaces the earlier one.
func (c *relayClient) hold(estR *session.Established, in relay.Inbound) {
	r := c.r
	dc := in.Datagram
	link := hopDatagrams(estR)
	if link == nil || len(in.Incoming.Source) != 32 {
		dc.Close()
		return
	}
	dc.SetLink(link)
	key := dgHeldKey{estR.Peer.DeviceID, dc.CID()}
	h := &dgHeld{dc: dc, source: [32]byte(in.Incoming.Source), link: link}
	h.timer = time.AfterFunc(dgHoldWait, func() { c.dropHeld(key, h) })
	r.dg.mu.Lock()
	replaced := r.dg.putHeld(key, h)
	r.dg.mu.Unlock()
	for _, o := range replaced {
		o.timer.Stop()
		o.dc.Close()
	}
}

// putHeld holds h under key and returns what it replaces: one circuit per source. The caller holds mu.
func (d *dgramState) putHeld(key dgHeldKey, h *dgHeld) []*dgHeld {
	var replaced []*dgHeld
	for k, o := range d.held {
		if o.source == h.source {
			replaced = append(replaced, o)
			delete(d.held, k)
		}
	}
	d.held[key] = h
	return replaced
}

func (c *relayClient) dropHeld(key dgHeldKey, h *dgHeld) {
	r := c.r
	r.dg.mu.Lock()
	cur := r.dg.held[key]
	if cur == h {
		delete(r.dg.held, key)
	}
	r.dg.mu.Unlock()
	if cur == h {
		h.timer.Stop()
		h.dc.Close()
	}
}

// onDgramAttach handles DGRAM_ATTACH of the authenticated peer of a session. It names a relay path of
// this session and a datagram circuit: only a circuit this node opened for that path, or one it was
// offered for that peer through the relay of that path, is attached; anything else changes nothing.
// takeOut removes and returns the circuit this node opened for session sess that the DGRAM_ATTACH a, which came
// over circ, names back: the one with that cid, opened for exactly that path of that session's circuit.
func (d *dgramState) takeOut(sess *mux.Session, circ *relay.Circuit, a frame.DgramAttach) *dgOut {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := dgOutKey{sess, a.CID}
	o := d.out[key]
	if o == nil || !o.names(circ, a.PathID) {
		return nil
	}
	delete(d.out, key)
	return o
}

// takeHeld removes and returns the circuit a relay offered that the DGRAM_ATTACH a, which came over circ from the
// node source, names: held for that source, from the relay that carries circ.
func (d *dgramState) takeHeld(circ *relay.Circuit, source [32]byte, a frame.DgramAttach) *dgHeld {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := dgHeldKey{circ.RelayDevice(), a.CID}
	h := d.held[key]
	if h == nil || h.source != source {
		return nil
	}
	delete(d.held, key)
	return h
}

func (c *relayClient) onDgramAttach(sess *mux.Session, f frame.Frame) {
	r := c.r
	a, err := frame.ParseDgramAttach(f.Payload)
	if err != nil {
		return
	}
	est := r.estOf(sess)
	if est == nil || !est.HasFeature(frame.FeatureRelayDatagram) {
		return
	}
	r.dg.attachSeen.Add(1)
	carrier, ok := sess.CarrierOfPath(a.PathID)
	if !ok {
		return
	}
	circ, ok := carrier.(*relay.Circuit)
	if !ok {
		return
	}
	// the dialer: the peer names back the circuit this node opened
	if o := r.dg.takeOut(sess, circ, a); o != nil {
		o.timer.Stop()
		o.dc.SetPeerMax(int(a.MaxPayload))
		circ.AttachDatagrams(o.dc)
		return
	}
	// the answering end: the peer names the circuit the relay offered
	h := r.dg.takeHeld(circ, est.Peer.NodeID, a)
	if h == nil {
		return
	}
	h.timer.Stop()
	h.dc.SetPeerMax(int(a.MaxPayload))
	circ.AttachDatagrams(h.dc)
	reply := frame.DgramAttach{PathID: a.PathID, CID: a.CID, MaxPayload: uint32(max(h.link.Max(), 0))}
	_ = sess.SendControl(frame.TypeDgramAttach, 0, reply.Append(nil))
}
