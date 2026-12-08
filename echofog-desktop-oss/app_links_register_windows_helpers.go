//go:build windows

package main

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// registerTempDirs are the folders a test run keeps its copies in: the system temp folder and TEMP, TMP.
func registerTempDirs() []string {
	return []string{os.TempDir(), os.Getenv("TEMP"), os.Getenv("TMP")}
}

// registerInstallDirs are the folders the installer puts the program in: Program Files and the per-user
// Programs folder. A copy there owns the links; a portable copy anywhere else does not.
func registerInstallDirs() []string {
	return []string{
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramW6432"),
		os.Getenv("ProgramFiles(x86)"),
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"),
	}
}

// processProfileDir is the user profile of the account the process runs as, from its token; an environment
// variable cannot change it. Empty when it cannot be read.
func processProfileDir() string {
	dir, err := windows.GetCurrentProcessToken().GetUserProfileDirectory()
	if err != nil {
		return ""
	}
	return dir
}

func fileExists(p string) bool {
	_, err := os.Stat(filepath.Clean(p))
	return err == nil
}
