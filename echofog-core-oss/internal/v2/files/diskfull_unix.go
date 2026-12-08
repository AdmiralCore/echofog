//go:build !windows

package files

import "syscall"

var noRoom = []error{syscall.ENOSPC, syscall.EDQUOT}
