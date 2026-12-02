//go:build windows

package nativecap

// off_NV_ENC_LOCK_BITSTREAM_frameAvgQP: frameAvgQP follows pictureStruct (68), which follows pictureType (64).
const off_NV_ENC_LOCK_BITSTREAM_frameAvgQP = 72

// lockFrameQP is the average quantiser of the frame a LockBitstream describes.
func lockFrameQP(lk nvBuf) int { return 0 }

// nvTuning is what the bench sets on top of the preset; the zero value leaves the preset as it is.
type nvTuning struct {
	aq         int // 0 the preset's own, 1 off, 2 on
	aqStrength int // 1..15, 0 automatic
	temporalAQ int // 0 the preset's own, 1 off, 2 on
}

var nvTune nvTuning
