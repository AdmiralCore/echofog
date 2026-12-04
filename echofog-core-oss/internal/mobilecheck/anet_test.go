//go:build !android && !ios

package mobilecheck

import (
	"net"
	"net/netip"
	"slices"
	"testing"

	"github.com/wlynxg/anet"
)

func addrsOf(t *testing.T, ifs []net.Interface, loopback bool) []string {
	t.Helper()
	var out []string
	for _, ifi := range ifs {
		if (ifi.Flags&net.FlagLoopback != 0) != loopback {
			continue
		}
		if ifi.Flags&net.FlagUp == 0 {
			t.Errorf("%s is not up", ifi.Name)
		}
		addrs, err := anet.InterfaceAddrsByInterface(&ifi)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				t.Fatalf("an address of type %T", a)
			}
			out = append(out, n.IP.String())
		}
	}
	slices.Sort(out)
	return out
}

// The stand-in for anet reports the addresses the host of a phone gives, with no look into the system.
func TestTheInterfacesOfAPhoneAreTheAddressesOfItsHost(t *testing.T) {
	var list []netip.Addr
	for _, s := range []string{"10.1.2.3", "127.0.0.1", "fe80::1", "2001:db8::5", "::ffff:192.0.2.7", "0.0.0.0"} {
		list = append(list, netip.MustParseAddr(s))
	}
	anet.SetSource(func() []netip.Addr { return list })
	defer anet.SetSource(nil)
	ifs, err := anet.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := addrsOf(t, ifs, false), []string{"10.1.2.3", "192.0.2.7", "2001:db8::5"}; !slices.Equal(got, want) {
		t.Errorf("addresses = %v, want %v", got, want)
	}
	if got, want := addrsOf(t, ifs, true), []string{"127.0.0.1"}; !slices.Equal(got, want) {
		t.Errorf("loopback addresses = %v, want %v", got, want)
	}
	list = nil
	if ifs, err = anet.Interfaces(); err != nil || len(ifs) != 0 {
		t.Errorf("a phone with no address has interfaces: %v %v", ifs, err)
	}
	anet.SetSource(nil)
	system, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	if ifs, err = anet.Interfaces(); err != nil || len(ifs) != len(system) {
		t.Errorf("with no host the system answers: %v %v", ifs, err)
	}
}
