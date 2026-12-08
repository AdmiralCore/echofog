//go:build !windows && !linux

package node

import "net"

// adapterKindOf: this system is not asked what an interface is, so every address counts.
func adapterKindOf(net.Interface) adapterKind { return adapterUnknown }
