//go:build !unix && !windows

package sockbuf

func granted(any) (int, int, bool) { return 0, 0, false }
