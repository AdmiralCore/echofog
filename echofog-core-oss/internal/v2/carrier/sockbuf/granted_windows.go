//go:build windows

package sockbuf

import "syscall"

type rawer interface {
	SyscallConn() (syscall.RawConn, error)
}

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
		rb, e1 = syscall.GetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF)
		wb, e2 = syscall.GetsockoptInt(syscall.Handle(fd), syscall.SOL_SOCKET, syscall.SO_SNDBUF)
	}); err != nil || e1 != nil || e2 != nil {
		return 0, 0, false
	}
	return rb, wb, true
}
