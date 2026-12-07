package convlog

import "encoding/hex"

// HighestOwnLane is the highest lane number of this account of which any conversation holds an event.
func (l *Log) HighestOwnLane() (uint32, error) {
	metas, err := l.Conversations()
	if err != nil {
		return 0, err
	}
	var out uint32
	for _, m := range metas {
		for _, w := range m.writers(l.self) {
			_, lane := splitWriter(w)
			if b, err := hex.DecodeString(lane); err == nil && validLane(b) {
				out = max(out, uint32(b[0]))
			}
		}
	}
	return out, nil
}
