package media

import "time"

// FrameVideoRS is a Reed-Solomon parity of a block of a stream's video fragments (fecrs.go). Not sent yet.
const FrameVideoRS FrameKind = 0x07

const (
	rsMaxData   = 48
	rsMaxParity = 16
	rsMaxRuns   = 7
)

type rsParity struct {
	class   uint8
	j, m    uint8
	members []fecRef
	shard   []byte
}

func rsEncode(class uint8, members []fecRef, frags []fecFrag, m int) ([][]byte, error) {
	return nil, nil
}

func rsParse(first uint32, j, m uint8, payload []byte) (*rsParity, error) { return &rsParity{}, nil }

func rsRecover(members []fecRef, have []*fecFrag, parities []*rsParity) (map[int]fecFrag, bool) {
	return nil, false
}

type rsOut struct {
	streamID string
	first    uint32
	j, m     uint8
	class    uint8
	layered  bool
	payload  []byte
}

type rsSender struct{}

func newRSSender() *rsSender { return &rsSender{} }

func (s *rsSender) add(streamID string, seq uint32, wire [][]byte, rtp []byte, share float64, now time.Time) []rsOut {
	return nil
}

func (s *rsSender) flush(share float64, now time.Time) []rsOut { return nil }
