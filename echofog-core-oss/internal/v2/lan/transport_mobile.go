//go:build ios

package lan

import "errors"

// NetTransport is a no-op on iOS, where v2 has no nearby contacts yet (platforms.md; auto-lan.md §10). It has the
// fields of the real transport, so that its callers build everywhere.
type NetTransport struct {
	List    func() ([]IfaceInfo, error)
	Control func(fd uintptr) error
}

var errUnsupported = errors.New("lan: multicast discovery is not built into this core")

func (NetTransport) Interfaces() ([]IfaceInfo, error) { return nil, errUnsupported }
func (NetTransport) Open(IfaceInfo) (Conn, error)     { return nil, errUnsupported }
