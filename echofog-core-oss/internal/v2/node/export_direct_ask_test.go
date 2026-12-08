package node

import (
	"context"
	"time"
)

// DirectAsksForTest is how many circuits this node opened for the exchange of addresses alone.
func (r *Runtime) DirectAsksForTest() int { return int(r.relayc.directAsks.Load()) }

// RebindForTest repairs the circuit of the session with a device, as after a loss.
func (r *Runtime) RebindForTest(peer DeviceID) error {
	est := r.liveMainSession(peer)
	if est == nil {
		return ErrNoSession
	}
	ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
	defer cancel()
	return r.replaceCircuit(ctx, est)
}

// RelayActiveCircuitsForTest is how many circuits the node's relay holds now.
func (r *Runtime) RelayActiveCircuitsForTest() int { return r.relaySrv.ActiveCircuits() }

// HasPassOfForTest says whether the device gave this node a pass of its own.
func (r *Runtime) HasPassOfForTest(peer DeviceID) bool {
	secret, space, shared := r.dialSecret([32]byte(peer))
	return secret != nil && !space && !shared
}

// PassSecretForTest is the secret this node dials the device with.
func (r *Runtime) PassSecretForTest(peer DeviceID) []byte {
	secret, _, _ := r.dialSecret([32]byte(peer))
	return secret
}

// RepairWantsAddrForTest says whether a repair of the session with a device would ask for the
// exchange of addresses.
func (r *Runtime) RepairWantsAddrForTest(peer DeviceID) (bool, error) {
	est := r.liveMainSession(peer)
	if est == nil {
		return false, ErrNoSession
	}
	card := r.repairCard(est.SID)
	if card == nil {
		card = r.cardBook.Latest(est.Peer.DeviceID)
	}
	if card == nil {
		return false, ErrNoPeerCard
	}
	_, co := r.repairRoute(est, card)
	return co.WantAddr, nil
}
