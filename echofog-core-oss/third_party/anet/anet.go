// Package anet stands in for github.com/wlynxg/anet (see README.md).
package anet

import (
	"net"
	"net/netip"
)

// SetSource gives the addresses of the device.
func SetSource(func() []netip.Addr) {}

// Interfaces returns the network interfaces.
func Interfaces() ([]net.Interface, error) { return net.Interfaces() }

// InterfaceAddrs returns the unicast addresses of all interfaces.
func InterfaceAddrs() ([]net.Addr, error) { return net.InterfaceAddrs() }

// InterfaceByIndex returns the interface of an index.
func InterfaceByIndex(index int) (*net.Interface, error) { return net.InterfaceByIndex(index) }

// InterfaceByName returns the interface of a name.
func InterfaceByName(name string) (*net.Interface, error) { return net.InterfaceByName(name) }

// InterfaceAddrsByInterface returns the unicast addresses of one interface.
func InterfaceAddrsByInterface(ifi *net.Interface) ([]net.Addr, error) { return ifi.Addrs() }

// SetAndroidVersion has nothing to choose here.
func SetAndroidVersion(uint) {}
