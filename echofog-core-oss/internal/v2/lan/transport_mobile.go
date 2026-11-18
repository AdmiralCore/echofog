//go:build android || ios

package lan

import "errors"

// NetTransport is a no-op on mobile cores: multicast needs a lock on Android and v2 does not use it
// (platforms.md; auto-lan.md §10).
type NetTransport struct{}

var errUnsupported = errors.New("lan: multicast discovery is not built into mobile cores")

func (NetTransport) Interfaces() ([]IfaceInfo, error) { return nil, errUnsupported }
func (NetTransport) Open(IfaceInfo) (Conn, error)     { return nil, errUnsupported }
