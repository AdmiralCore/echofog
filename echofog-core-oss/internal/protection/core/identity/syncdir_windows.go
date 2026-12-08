package identity

// syncDir does nothing: Windows has no flush of a folder, and NTFS journals the rename.
func syncDir(string) error { return nil }
