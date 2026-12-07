package storage

// Salvager is a Storage that can tell which records under a prefix no longer read.
type Salvager interface {
	// Salvage returns the records that read and the keys of those that do not.
	Salvage(prefix []byte) (good []Entry, damaged [][]byte, err error)
}
