package node

import (
	"errors"

	"github.com/echofog/echofog-core/internal/v2/lan"
)

// LANStatus is the "find friends on this network" setting and what it does now.
type LANStatus struct {
	Mode   string   `json:"mode"`
	State  string   `json:"state"`
	Locked string   `json:"locked,omitempty"`
	Nearby []string `json:"nearby"`
}

func (n *NodeApi) GetLANDiscovery() (LANStatus, error) { return LANStatus{}, errors.New("todo") }
func (n *NodeApi) SetLANDiscovery(mode string) error   { return errors.New("todo") }

func (n *NodeApi) lanSettings() lan.Settings { return lan.Settings{} }
