//go:build unix

package sockbuf

import (
	"runtime"
	"syscall"
)

type rawer interface {
	SyscallConn() (syscall.RawConn, error)
}

// granted reads SO_RCVBUF and SO_SNDBUF. Linux reports twice the requested size (bookkeeping
// overhead), so the value is halved there.
func granted(c any) (int, int, bool) {
	rw, ok := c.(rawer)
	if !ok {
		return 0, 0, false
	}
	rc, err := rw.SyscallConn()
	if err != nil {
		return 0, 0, false
	}
	var rb, wb int
	var e1, e2 error
	if err := rc.Control(func(fd uintptr) {
		rb, e1 = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
		wb, e2 = syscall.GetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF)
	}); err != nil || e1 != nil || e2 != nil {
		return 0, 0, false
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "android" {
		rb, wb = rb/2, wb/2
	}
	return rb, wb, true
}
