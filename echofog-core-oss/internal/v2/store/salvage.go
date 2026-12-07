package store

import "bytes"

// Salvager is a KV whose scan can pass over values that do not open (a failed disk write, another program). Scan
// itself fails on one: a caller that can live without a record, or get it again, asks here.
type Salvager interface {
	// Salvage is ScanFrom that names the keys of damaged values instead of failing; they count against limit.
	Salvage(prefix, start []byte, limit int) (entries []Entry, damaged [][]byte, err error)
}

var _ Salvager = (*namespace)(nil)

func (n *namespace) Salvage(prefix, start []byte, limit int) ([]Entry, [][]byte, error) {
	return n.walk(prefix, start, limit, true)
}

// ScanReadable is a page of the records under prefix after start, damaged ones left out. next is the cursor of the
// page after it, nil when this was the last one. A KV that cannot salvage is scanned.
func ScanReadable(kv KV, prefix, start []byte, limit int) (entries []Entry, next []byte, err error) {
	var damaged [][]byte
	switch s, ok := kv.(Salvager); {
	case ok:
		entries, damaged, err = s.Salvage(prefix, start, limit)
	case start == nil:
		entries, err = kv.Scan(prefix, limit)
	default:
		entries, err = kv.ScanFrom(prefix, start, limit)
	}
	if err != nil || len(entries)+len(damaged) < limit {
		return entries, nil, err
	}
	if len(entries) > 0 {
		next = entries[len(entries)-1].Key
	}
	if len(damaged) > 0 && bytes.Compare(damaged[len(damaged)-1], next) > 0 {
		next = damaged[len(damaged)-1]
	}
	return entries, next, nil
}
