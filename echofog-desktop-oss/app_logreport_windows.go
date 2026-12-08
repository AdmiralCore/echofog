package main

import "golang.org/x/sys/windows"

// desktopDir is the user's desktop as Windows knows it (it may be moved, into OneDrive for one).
func desktopDir() string {
	if dir, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0); err == nil && dir != "" {
		return dir
	}
	return homeDesktop()
}
