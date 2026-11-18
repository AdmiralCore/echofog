//go:build linux || android

package sockbuf

func fixLinux(n int) int { return n / 2 }
