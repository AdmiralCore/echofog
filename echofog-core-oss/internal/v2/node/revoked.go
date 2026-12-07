package node

import (
	"errors"

	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// revokedPeer says the account of the peer removed the device the card is of.
func (r *Runtime) revokedPeer(info *handshake.CardInfo) bool {
	return r.cardBook.Revoked(info.NodeID, info.DeviceID)
}

// revokedList is the list that removed the device of the peer, nil when it is not removed.
func (r *Runtime) revokedList(info *handshake.CardInfo) []byte {
	if !r.revokedPeer(info) {
		return nil
	}
	dl := r.cardBook.DeviceList(info.NodeID)
	if dl == nil {
		return nil
	}
	return dl.Env.Raw
}

// takeRevocation takes the list a peer refused this device with: signed by this account, it goes into the card book like
// any other list of it, and the rules of every list say whether it counts and whether it removes this device.
func (r *Runtime) takeRevocation(ended error) {
	var rej *mux.RejectError
	if !errors.As(ended, &rej) || len(rej.Devices) == 0 {
		return
	}
	dl, err := objects.VerifyCarriedDeviceList(rej.Devices, r.clock.Now())
	if err != nil || dl.NodeID != [32]byte(r.identity.NodeID) {
		return
	}
	r.log.Info("node: a peer refused this device with a list of the account")
	r.sawList(dl.Env.Seq)
	_ = r.cardBook.AddDeviceList(dl)
	if _, err := r.accountList(); err != nil { // applied at once: what this device is now does not wait for a reader
		r.log.Warn("node: device list from a refusal", "err", err)
	}
}

// dropRevoked ends the sessions with devices their account has removed.
func (r *Runtime) dropRevoked(account [32]byte) {
	r.mu.Lock()
	table := r.table
	r.mu.Unlock()
	if table == nil {
		return
	}
	for _, est := range table.Sessions() {
		if est.Peer != nil && est.Peer.NodeID == account && r.revokedPeer(est.Peer) {
			r.log.Info("node: session with a removed device closed")
			// told why, and not waited for: its open streams end with the session
			_ = est.Session.GoAway(frame.CodeGoingAway, "device-revoked", r.cfg.RetryAfter)
			_ = est.Session.Close()
		}
	}
}
