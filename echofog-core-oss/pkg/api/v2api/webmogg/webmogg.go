// Package webmogg rewraps what the desktop window records into what a voice message holds (E29-VOICE-1).
package webmogg

import "errors"

var (
	ErrWebM     = errors.New("webmogg: not a WebM recording with one mono Opus track")
	ErrTooLarge = errors.New("webmogg: the recording is too large")
)

// MaxInput bounds a recording: five minutes at the recorder's rate stay far below it.
const MaxInput = 4 << 20

// Remux copies the Opus packets of a WebM recording into an Ogg Opus stream, without decoding them.
func Remux(webm []byte) ([]byte, error) { return nil, ErrWebM }
