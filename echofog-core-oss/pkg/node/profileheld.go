package node

// DirHeld reports whether a running process, this one included, has the database in dir open. It takes nothing and
// changes nothing; a directory that is not there is not held.
func DirHeld(dir string) bool { return dirHeld(dir) }
