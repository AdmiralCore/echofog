package node

import "errors"

var errOwnRouteWallet = errors.New("own route: the TON wallet does not connect to its servers")

// V2Blocked reports that protocol 2 did not start its network. Not written yet.
func (n *NodeApi) V2Blocked() bool { return false }
