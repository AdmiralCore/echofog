package lan

// transport_mobile.go holds the no-op NetTransport of the mobile cores (android, ios): multicast needs a lock on
// Android and v2 does not use it there (platforms.md §1.1, auto-lan.md §10). On every other platform
// transport_net.go defines NetTransport. This file is the portable half of that pair: it declares nothing.
