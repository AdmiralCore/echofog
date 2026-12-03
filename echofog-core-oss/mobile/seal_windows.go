package mobile

// syncDirectory does nothing: Windows opens no directory for a sync. The binding runs there in tests only.
func syncDirectory(string) error { return nil }
