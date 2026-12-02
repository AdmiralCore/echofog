//go:build !linux

package relay

func (systemProbe) UDPBufErrors() (uint64, uint64, bool) { return 0, 0, false }
