// Package lan finds contacts on the local link without the internet (docs/protocol/v2/auto-lan.md).
//
// The core is sans-IO: Engine turns received datagrams and ticks into datagrams to send and
// events, with the clock, the randomness, the contact directory and the handshake keys injected.
// Manager (manager.go) drives an Engine over real or in-memory sockets and enforces the switch of
// §8. Nothing here opens a connection to a contact: the Dial event asks the node for the ordinary
// v2 handshake over the address a valid ack named.
package lan

import (
	"io"
	"net/netip"
	"time"
)

// Wire constants (auto-lan.md §3.1, §4).
const (
	// PacketLen is the length of every datagram of the feature (§4).
	PacketLen = 96
	// EpochSeconds is the epoch length (§2).
	EpochSeconds = 600
	// Port is the UDP destination port of beacons (§4.1).
	Port = 47813
	// Group4 and Group6 are the link-local multicast groups (§4.1).
	Group4 = "224.0.0.241"
	Group6 = "ff02::ec10"
	// SlotsPerBeacon is the number of tag slots of one beacon (§4.1).
	SlotsPerBeacon = 8
	// MaxDevices is the size of the beacon and listener set (§4.5).
	MaxDevices = 64
	// MaxPorts is the number of listener ports an ack may carry (§4.3).
	MaxPorts = 4
	// MaxInterfaces is the number of interfaces beaconed (§7.1).
	MaxInterfaces = 4

	// Labels (§3.1).
	LabelPair = "echofog/autolan/pair"
	LabelTag  = "echofog/autolan/tag"
	LabelSeal = "echofog/autolan/seal"
)

// DeviceID names a contact's device (objects.md §1).
type DeviceID [32]byte

// Device is one device of a mutual contact, with the keys the pair key is made from (§2, §4.5).
type Device struct {
	ID DeviceID
	// HS are the peer device's bound hs_key values, newest first (current, then prev_hs): at most 2 are used.
	HS [][]byte
	// Active orders the set when it is larger than MaxDevices (most recent first).
	Active time.Time
	// Muted devices are neither beaconed nor answered (§4.5).
	Muted bool
}

// Directory lists the mutual contact devices whose hs_key is bound (§2). It is read on every tick.
type Directory interface {
	Devices() []Device
}

// Keys gives access to the node's own hs keys without handing out private bytes (§3.2).
type Keys interface {
	// Publics returns the own public hs keys, newest first (current, previous); at most 2 are used.
	Publics() [][]byte
	// DH computes X25519 between the private key of the own public key own and peer.
	DH(own, peer []byte) ([]byte, error)
}

// Env injects time and randomness.
type Env struct {
	Now  func() time.Time
	Rand io.Reader
}

// PortSuite is one listener of the node an ack announces (§4.3).
type PortSuite struct {
	Suite uint16
	Port  uint16
}

// Iface describes the interface an engine call refers to.
type Iface struct {
	Index int
	// Addr is the address beacons are sent from: the primary IPv4 address, or the link-local IPv6
	// address of the interface (§4.1). It is the src_ip16 of every tag.
	Addr netip.Addr
	// Zone is the IPv6 zone of the interface.
	Zone string
	// Prefixes are the on-link subnets of the interface (§5.2).
	Prefixes []netip.Prefix
}

// Out is one datagram to send. A datagram always leaves from the beacon socket of its interface (§4.4).
type Out struct {
	Iface     int
	To        netip.AddrPort // zero for a multicast beacon
	Multicast bool
	// Delay is how long to wait before sending (spreading of groups and the probe delay of §6.3 R6).
	Delay time.Duration
	Data  []byte
	// ViaPort is the local port of the beacon socket the datagram that caused this one arrived on; 0 means the
	// current beacon socket. It keeps an ack on the socket the peer probed even after a rotation (§4.4).
	ViaPort uint16
}

// EventKind classifies an engine event.
type EventKind uint8

const (
	// EventNearbyOn says a valid ack or probe proved the device on the link.
	EventNearbyOn EventKind = iota + 1
	// EventNearbyOff says the device was not heard for 90 s.
	EventNearbyOff
	// EventDial asks the node to dial the device over Addr and Ports (§5.2).
	EventDial
)

// Event is something the node must act on. It never leaves the process as it is: the node maps it
// to the lan.* events of §8.1, which hold no address, port, tag or nonce.
type Event struct {
	Kind   EventKind
	Device DeviceID
	Iface  int
	Addr   netip.Addr
	Zone   string
	// Ports are the announced listener ports; the first is tried first (§5.2).
	Ports []PortSuite
	// Delay is 0 for the device with the lower ID and 5 s for the other (§4.4).
	Delay time.Duration
}

// Result is what one Receive call produced.
type Result struct {
	Out    []Out
	Events []Event
}

// Config is what NewEngine needs.
type Config struct {
	Self      DeviceID
	Directory Directory
	Keys      Keys
	Env       Env
	// Ports returns the node's current listener ports for acks.
	Ports func() []PortSuite
}

// Stats counts drops by class. It holds no address, tag, nonce or contact (§7.3).
type Stats struct {
	BadLength, BadIface, SourceLimit, AggregateLimit, GlobalLimit uint64
	NoMatch, Replay, OffLink, ProbeBudget, AckBudget              uint64
	BadAck, BadProbe, DialLimit                                   uint64
	Matched, ProbesSent, AcksSent, AcksAccepted                   uint64
}
