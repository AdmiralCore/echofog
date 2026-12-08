//go:build windows

package main

import (
	"os"
	"path/filepath"
)

// registerTempDirs are the folders a test run keeps its copies in: the system temp folder and TEMP, TMP.
func registerTempDirs() []string {
	return []string{os.TempDir(), os.Getenv("TEMP"), os.Getenv("TMP")}
}

func fileExists(p string) bool {
	_, err := os.Stat(filepath.Clean(p))
	return err == nil
}
