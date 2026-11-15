package rewind

import (
	"errors"
	"io"
	"time"
)

// Errors of a clip.
var (
	// ErrNoClip means there is nothing to cut: no cursor, or no key picture under it.
	ErrNoClip = errors.New("rewind: nothing to cut a clip from")
	// ErrClipTooLarge means the clip would be bigger than the limit; shorten it.
	ErrClipTooLarge = errors.New("rewind: the clip is too large")
)

// ClipLimits bound a clip.
type ClipLimits struct {
	MaxBytes    int           // of picture and sound together
	MaxDuration time.Duration // 0: no limit but what the cursor holds
}

// ClipInfo describes a clip that was written.
type ClipInfo struct {
	Duration      time.Duration
	VideoFrames   int
	AudioPackets  int
	DroppedFrames int // pictures left out after a hole in the stream
	Bytes         int
}

// WriteClip reads c to its end and writes an MP4 (H.264 and Opus) to w.
func WriteClip(c *Cursor, w io.Writer, lim ClipLimits) (ClipInfo, error) {
	return ClipInfo{}, ErrNoClip
}
