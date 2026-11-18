//go:build unix && !linux && !android

package sockbuf

func fixLinux(n int) int { return n }
