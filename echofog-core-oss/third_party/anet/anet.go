// Package anet stands in for github.com/wlynxg/anet (see README.md).
//
// pion asks it for the network interfaces. Android 11 and later refuse that question to an app, so the host of the
// phone gives the addresses of the device (SetSource). Without a source the package net answers, as the original
// does everywhere but on Android.
package anet

import (
	"errors"
	"net"
	"net/netip"
	"sync"
)

var (
	mu     sync.RWMutex
	source func() []netip.Addr
)

// SetSource gives the addresses of the device; nil lets the system answer again. The function is called from any
// goroutine.
func SetSource(f func() []netip.Addr) {
	mu.Lock()
	defer mu.Unlock()
	source = f
}

func current() func() []netip.Addr {
	mu.RLock()
	defer mu.RUnlock()
	return source
}

// The two interfaces made of the addresses of a source.
const (
	loopbackIndex = 1
	deviceIndex   = 2
)

var errNoInterface = errors.New("anet: no such network interface")

// addresses are the addresses of one made-up interface. An IPv6 link-local address needs the name of a real
// interface to be used, which a source does not give: it is left out.
func addresses(list []netip.Addr, loopback bool) []net.Addr {
	var out []net.Addr
	for _, a := range list {
		a = a.Unmap().WithZone("")
		if !a.IsValid() || a.IsUnspecified() || a.IsMulticast() || a.IsLoopback() != loopback || (a.Is6() && a.IsLinkLocalUnicast()) {
			continue
		}
		bits := a.BitLen()
		out = append(out, &net.IPNet{IP: net.IP(a.AsSlice()), Mask: net.CIDRMask(bits, bits)})
	}
	return out
}

func made(list []netip.Addr) []net.Interface {
	var out []net.Interface
	if len(addresses(list, true)) > 0 {
		out = append(out, net.Interface{Index: loopbackIndex, MTU: 65536, Name: "lo", Flags: net.FlagUp | net.FlagRunning | net.FlagLoopback})
	}
	if len(addresses(list, false)) > 0 {
		out = append(out, net.Interface{Index: deviceIndex, MTU: 1500, Name: "device", Flags: net.FlagUp | net.FlagRunning})
	}
	return out
}

// Interfaces returns the network interfaces.
func Interfaces() ([]net.Interface, error) {
	if f := current(); f != nil {
		return made(f()), nil
	}
	return net.Interfaces()
}

// InterfaceAddrs returns the unicast addresses of all interfaces.
func InterfaceAddrs() ([]net.Addr, error) {
	if f := current(); f != nil {
		list := f()
		return append(addresses(list, true), addresses(list, false)...), nil
	}
	return net.InterfaceAddrs()
}

// InterfaceByIndex returns the interface of an index.
func InterfaceByIndex(index int) (*net.Interface, error) {
	if f := current(); f != nil {
		return find(made(f()), func(i net.Interface) bool { return i.Index == index })
	}
	return net.InterfaceByIndex(index)
}

// InterfaceByName returns the interface of a name.
func InterfaceByName(name string) (*net.Interface, error) {
	if f := current(); f != nil {
		return find(made(f()), func(i net.Interface) bool { return i.Name == name })
	}
	return net.InterfaceByName(name)
}

func find(list []net.Interface, is func(net.Interface) bool) (*net.Interface, error) {
	for _, i := range list {
		if is(i) {
			return &i, nil
		}
	}
	return nil, errNoInterface
}

// InterfaceAddrsByInterface returns the unicast addresses of one interface.
func InterfaceAddrsByInterface(ifi *net.Interface) ([]net.Addr, error) {
	if ifi == nil {
		return nil, errNoInterface
	}
	if f := current(); f != nil {
		return addresses(f(), ifi.Index == loopbackIndex), nil
	}
	return ifi.Addrs()
}

// SetAndroidVersion has nothing to choose here.
func SetAndroidVersion(uint) {}
