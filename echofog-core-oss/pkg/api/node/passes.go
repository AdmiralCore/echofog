package node

import (
	"errors"
	"github.com/echofog/echofog-core/pkg/api/v2api"

	"github.com/echofog/echofog-core/internal/network/access"
	"github.com/echofog/echofog-core/pkg/api/types"
	coreNode "github.com/echofog/echofog-core/pkg/node"
)

// Passes of a hidden or isolated node: personal invitation links with a term, a number of devices
// and an optional traffic allowance, for an owner who takes payment their own way. See
// docs/operator-api.md.

// PassView is a pass as its owner sees it.
type PassView = types.PassView

type PassRequest = v2api.PassRequest

func passSpec(r PassRequest) access.PassSpec {
	return access.PassSpec{Label: r.Label, Days: r.Days, MaxDevices: r.Devices, QuotaGB: r.GB}
}

func (n *NodeApi) passNode() (*coreNode.Node, error) {
	if n.node == nil {
		return nil, errors.New("node not started")
	}
	return n.node, nil
}

// ListPasses returns every pass, newest first.
func (n *v1NetBackend) ListPasses() ([]PassView, error) {
	nd, err := n.passNode()
	if err != nil {
		return nil, err
	}
	return nd.ListPasses()
}

// GetPass returns one pass.
func (n *v1NetBackend) GetPass(id string) (PassView, error) {
	nd, err := n.passNode()
	if err != nil {
		return PassView{}, err
	}
	return nd.GetPass(id)
}

// CreatePass makes a pass and returns it with its link.
func (n *v1NetBackend) CreatePass(r PassRequest) (PassView, error) {
	nd, err := n.passNode()
	if err != nil {
		return PassView{}, err
	}
	return nd.CreatePass(passSpec(r))
}

// ExtendPass renews a pass: after a payment, add days or traffic; it also lifts a revocation.
func (n *v1NetBackend) ExtendPass(id string, r PassRequest) (PassView, error) {
	nd, err := n.passNode()
	if err != nil {
		return PassView{}, err
	}
	return nd.ExtendPass(id, passSpec(r), r.ResetUsage)
}

// RevokePass stops a pass and drops its devices; ExtendPass lets them in again.
func (n *v1NetBackend) RevokePass(id string) (PassView, error) {
	nd, err := n.passNode()
	if err != nil {
		return PassView{}, err
	}
	return nd.RevokePass(id)
}

// DeletePass forgets a pass and drops its devices.
func (n *v1NetBackend) DeletePass(id string) error {
	nd, err := n.passNode()
	if err != nil {
		return err
	}
	return nd.DeletePass(id)
}

// RemovePassDevice takes one device off a pass, freeing its place.
func (n *v1NetBackend) RemovePassDevice(id, peerID string) error {
	nd, err := n.passNode()
	if err != nil {
		return err
	}
	peer, err := types.PeerIDFromString(peerID)
	if err != nil {
		return errors.New("bad peer ID")
	}
	return nd.RemovePassDevice(id, peer)
}
