package lan

// transport_mobile.go holds the no-op NetTransport of the iOS core; on every other platform transport_net.go
// defines NetTransport (Android gives it the interfaces and a socket hook, auto-lan.md §8.2). This file is the
// portable half of that pair: it declares nothing.
