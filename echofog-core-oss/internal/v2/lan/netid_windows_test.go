//go:build windows

package lan

import (
	"net"
	"testing"
)

// The network the user can mark is the one of an interface that is up. The route library the code used named a
// disconnected Wi-Fi Direct adapter on a computer with ordinary Wi-Fi, so no network could be marked (1092).
func TestTheDefaultNetworkIsOfAnInterfaceThatIsUp(t *testing.T) {
	link, id, ok := defaultNetwork()
	if !ok {
		t.Skip("no default route with a gateway here")
	}
	ni, err := net.InterfaceByIndex(link)
	if err != nil || ni.Flags&net.FlagUp == 0 || id == "" {
		t.Fatalf("the default network is on interface %d (%v): not one that is up", link, err)
	}
}
