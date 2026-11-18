//go:build !windows && !android && !ios && !plan9 && !js

package lan

import (
	"syscall"
)

// reuseAddr lets several processes of the same family listen on the multicast port (§4.1).
func reuseAddr(network, address string, c syscall.RawConn) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	}); err != nil {
		return err
	}
	return serr
}
