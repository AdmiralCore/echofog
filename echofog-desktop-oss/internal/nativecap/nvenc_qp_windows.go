//go:build windows

package nativecap

// The values below are not from the generator (nvEncodeAPI.h is not on the machine this was written on): the layout is
// the header's 12.1 one, pictureType, pictureStruct, frameAvgQP, frameSatd one after another, and TestNvencQualityBench
// checks the value it reads against the bitrate (a lower rate gives a higher QP). enableTemporalAQ is bit 8 and
// aqStrength bits 12-15 of the rate-control flag word, next to the enableAQ (bit 3) the generator lists.
//
// off_NV_ENC_LOCK_BITSTREAM_frameAvgQP: frameAvgQP follows pictureStruct (68), which follows pictureType (64).
const off_NV_ENC_LOCK_BITSTREAM_frameAvgQP = 72

// lockFrameQP is the average quantiser of the frame a LockBitstream describes.
func lockFrameQP(lk nvBuf) int { return int(lk.get32(off_NV_ENC_LOCK_BITSTREAM_frameAvgQP)) }

// nvTuning is what the bench sets on top of the preset; the zero value leaves the preset as it is.
type nvTuning struct {
	aq         int // 0 the preset's own, 1 off, 2 on
	aqStrength int // 1..15, 0 automatic
	temporalAQ int // 0 the preset's own, 1 off, 2 on
	multiPass  int // 0 off (as the stream sets it), 1 quarter resolution, 2 full resolution
	minQP      int // 0 none, else the lowest QP of every frame type
}

var nvTune nvTuning

const (
	bits_RC_enableMinQP      = 1 // bit 0 of the flag word; minQP (three QPs: P, B, intra) at rc+40
	off_RC_minQP             = 40
	bits_RC_enableTemporalAQ = 1 << 8
	bits_RC_aqStrengthShift  = 12
	bits_RC_aqStrengthMask   = 15 << bits_RC_aqStrengthShift
)

// apply puts the bench's choices into the rate-control flag word.
func (t nvTuning) apply(bits uint32) uint32 {
	switch t.aq {
	case 1:
		bits &^= bits_RC_enableAQ | bits_RC_aqStrengthMask
	case 2:
		bits |= bits_RC_enableAQ
		bits = bits&^bits_RC_aqStrengthMask | uint32(t.aqStrength&15)<<bits_RC_aqStrengthShift
	}
	switch t.temporalAQ {
	case 1:
		bits &^= bits_RC_enableTemporalAQ
	case 2:
		bits |= bits_RC_enableTemporalAQ
	}
	return bits
}
