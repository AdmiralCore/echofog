//go:build !windows

package main

func desktopDir() string { return homeDesktop() }
