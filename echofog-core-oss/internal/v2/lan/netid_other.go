//go:build !linux && !windows && !ios && !plan9 && !js

package lan

import (
	"net"
	"net/netip"
)

// No way to read the gateway's hardware address here: no network can be marked, so auto mode stays quiet.
func gatewayMAC(_, _ netip.Addr, _ string) net.HardwareAddr { return nil }
